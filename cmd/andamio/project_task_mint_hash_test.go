package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Andamio-Platform/andamio-cli/internal/cardano"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/fxamacker/cbor/v2"
)

// A task record is linked to its task on chain only through the manager
// batch-status route (set_task_hash with status APPROVED). project task mint
// sets each minted task's hash there after signing and before submitting, and
// submits nothing when any task's hash cannot be set.

func fixLoginTask() mintTaskSource {
	return mintTaskSource{Index: 1, Status: "DRAFT", Title: "Fix login bug", ExpirationPosix: 4102444800000, LovelaceAmount: 5000000}
}

func fixLoginHash(t *testing.T) string {
	t.Helper()
	h, err := cardano.ComputeTaskHash(cardano.TaskData{ProjectContent: "Fix login bug", ExpirationTime: 4102444800000, LovelaceAmount: 5000000})
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	return h
}

func TestBuildManageTasksBody_DraftGetsItsHashSet(t *testing.T) {
	_, summaries, err := buildManageTasksBody("m", "p", "s", []mintTaskSource{fixLoginTask()}, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	items := taskHashItems(summaries)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want one", items)
	}
	if items[0] != (taskHashItem{Index: 1, Status: "APPROVED", SetTaskHash: fixLoginHash(t)}) {
		t.Errorf("item = %+v", items[0])
	}
}

// A task approved with the hash its data produces (a re-run after a failed
// submit, or another client) is minted, and its hash is not set again.
func TestBuildManageTasksBody_ApprovedWithItsHashIsMinted(t *testing.T) {
	src := fixLoginTask()
	src.Status, src.StoredHash = "APPROVED", strings.ToUpper(fixLoginHash(t))
	body, summaries, err := buildManageTasksBody("m", "p", "s", []mintTaskSource{src}, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(body.TasksToAdd) != 1 {
		t.Errorf("tasks_to_add = %d entries, want 1", len(body.TasksToAdd))
	}
	if items := taskHashItems(summaries); len(items) != 0 {
		t.Errorf("items = %+v, want none: the task already holds its hash", items)
	}
}

func TestBuildManageTasksBody_ApprovedRefusals(t *testing.T) {
	cases := []struct {
		name, stored, want string
	}{
		{"approved without a hash", "", "holds no task hash"},
		{"approved with another hash", strings.Repeat("0", 64), "hashes to"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := fixLoginTask()
			src.Status, src.StoredHash = "APPROVED", tc.stored
			_, _, err := buildManageTasksBody("m", "p", "s", []mintTaskSource{src}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestTaskSourceFromItem_ReadsStoredHash(t *testing.T) {
	src, ok := taskSourceFromItem(map[string]interface{}{"task_index": float64(1), "task_status": "APPROVED", "task_hash": "abc"})
	if !ok || src.StoredHash != "abc" {
		t.Errorf("src = %+v, ok %v; want StoredHash abc", src, ok)
	}
}

// batchStatusClient serves the batch-status route with answer and records the
// request body.
func batchStatusClient(t *testing.T, status int, answer string) (*client.Client, *map[string]interface{}) {
	t.Helper()
	got := map[string]interface{}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != taskBatchStatusPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return client.New(&config.Config{BaseURL: srv.URL}), &got
}

var twoHashItems = []taskHashItem{
	{Index: 1, Status: "APPROVED", SetTaskHash: "h1"},
	{Index: 2, Status: "APPROVED", SetTaskHash: "h2"},
}

func TestSetTaskHashes_SendsEachTask(t *testing.T) {
	c, got := batchStatusClient(t, http.StatusOK, `{"success":true,"results":[{"index":1,"success":true},{"index":2,"success":true}]}`)
	if err := setTaskHashes(context.Background(), c, "proj-1", "state-1", twoHashItems); err != nil {
		t.Fatalf("setTaskHashes: %v", err)
	}
	if (*got)["contributor_state_id"] != "state-1" {
		t.Errorf("contributor_state_id = %v", (*got)["contributor_state_id"])
	}
	tasks, _ := (*got)["tasks"].([]interface{})
	if len(tasks) != 2 {
		t.Fatalf("tasks = %v, want 2", (*got)["tasks"])
	}
	first, _ := tasks[0].(map[string]interface{})
	if first["index"] != float64(1) || first["status"] != "APPROVED" || first["set_task_hash"] != "h1" {
		t.Errorf("first task = %v", first)
	}
}

// The route answers 200 and writes every task it can; a refused task fails on
// its own. That is an error naming each failed task and the API's reason, and
// saying the others are APPROVED.
func TestSetTaskHashes_ItemFailureIsAnError(t *testing.T) {
	c, _ := batchStatusClient(t, http.StatusOK, `{"success":false,"results":[
		{"index":1,"success":true},
		{"index":2,"success":false,"error":"Task is on chain; it cannot return to DRAFT or change its hash"}]}`)
	err := setTaskHashes(context.Background(), c, "proj-1", "state-1", twoHashItems)
	if err == nil {
		t.Fatal("a failed task must be an error")
	}
	for _, want := range []string{"1 of 2", "task 2: Task is on chain", "nothing was submitted", "other 1 task(s) are now APPROVED"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q\nmissing %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "task 1:") {
		t.Errorf("error %q names a task that succeeded", err)
	}
}

func TestSetTaskHashes_AllFailedSaysNoneSet(t *testing.T) {
	c, _ := batchStatusClient(t, http.StatusOK, `{"success":false,"results":[{"index":1,"success":false},{"index":2,"success":false,"error":"x"}]}`)
	err := setTaskHashes(context.Background(), c, "proj-1", "state-1", twoHashItems)
	if err == nil || !strings.Contains(err.Error(), "2 of 2") || !strings.Contains(err.Error(), "task 1: no reason given") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "APPROVED") {
		t.Errorf("error %q says tasks were approved when none were", err)
	}
}

func TestSetTaskHashes_ResultCountMismatch(t *testing.T) {
	c, _ := batchStatusClient(t, http.StatusOK, `{"success":true,"results":[{"index":1,"success":true}]}`)
	err := setTaskHashes(context.Background(), c, "proj-1", "state-1", twoHashItems)
	if err == nil || !strings.Contains(err.Error(), "1 result(s) for 2 task(s)") {
		t.Fatalf("err = %v", err)
	}
}

func TestSetTaskHashes_HTTPError(t *testing.T) {
	c, _ := batchStatusClient(t, http.StatusForbidden, `{"error":"Requires a manager of the project"}`)
	if err := setTaskHashes(context.Background(), c, "proj-1", "state-1", twoHashItems); err == nil {
		t.Fatal("a refused request must be an error")
	}
}

// --- Command level: the order of the writes. ---

// unsignedTestTx is a minimal transaction the CLI can sign.
func unsignedTestTx(t *testing.T) string {
	t.Helper()
	body, err := cbor.Marshal(map[uint]interface{}{0: []interface{}{}, 1: []interface{}{}, 2: uint(200000)})
	if err != nil {
		t.Fatalf("cbor: %v", err)
	}
	tx, err := cbor.Marshal([]interface{}{cbor.RawMessage(body), map[uint]interface{}{}, true, nil})
	if err != nil {
		t.Fatalf("cbor: %v", err)
	}
	return hex.EncodeToString(tx)
}

// mintFlowStub serves a whole task mint: reads, build, batch-status, submit
// and register, recording the order of the writes.
type mintFlowStub struct {
	mu          sync.Mutex
	unsignedTx  string
	batchAnswer string
	events      []string
	batchBody   map[string]interface{}
}

func (s *mintFlowStub) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/project/manager/projects/list"):
			_, _ = w.Write([]byte(managerProjectsList))
		case strings.HasSuffix(r.URL.Path, "/project/manager/tasks/list"):
			_, _ = w.Write([]byte(`{"data":[{"task_index":1,"task_status":"DRAFT","lovelace_amount":5000000,"expiration_posix":4102444800000,"content":{"title":"Fix login bug"}}]}`))
		case r.URL.Path == "/api"+tasksManageEndpoint:
			s.events = append(s.events, "build")
			_, _ = w.Write([]byte(`{"unsigned_tx":"` + s.unsignedTx + `"}`))
		case r.URL.Path == taskBatchStatusPath:
			s.events = append(s.events, "batch-status")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &s.batchBody)
			_, _ = w.Write([]byte(s.batchAnswer))
		case r.URL.Path == "/submit":
			s.events = append(s.events, "submit")
			_, _ = w.Write([]byte(`"ok"`))
		case r.URL.Path == "/api/v2/tx/register":
			s.events = append(s.events, "register")
			_, _ = w.Write([]byte(`{"state":"pending"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no stub"}`))
		}
	}
}

func runMintFlow(t *testing.T, batchAnswer string) (*mintFlowStub, string, int) {
	t.Helper()
	stub := &mintFlowStub{unsignedTx: unsignedTestTx(t), batchAnswer: batchAnswer}
	srv := httptest.NewServer(stub.handler())
	t.Cleanup(srv.Close)

	bin := buildTestBinary(t)
	_, stderr, code := runCLIWithJWT(t, bin, srv.URL, "test-jwt", nil,
		"project", "task", "mint", "proj-1", "--alias", "manager-01", "--index", "1",
		"--skey", writeTestSkey(t), "--submit-url", srv.URL+"/submit", "--no-wait")
	return stub, stderr, code
}

func TestProjectTaskMint_SetsTaskHashBeforeSubmit(t *testing.T) {
	stub, stderr, code := runMintFlow(t, `{"success":true,"results":[{"index":1,"success":true}]}`)
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if got := strings.Join(stub.events, ","); got != "build,batch-status,submit,register" {
		t.Errorf("writes = %s, want build,batch-status,submit,register", got)
	}
	tasks, _ := stub.batchBody["tasks"].([]interface{})
	if len(tasks) != 1 {
		t.Fatalf("batch-status tasks = %v", stub.batchBody["tasks"])
	}
	item, _ := tasks[0].(map[string]interface{})
	if item["index"] != float64(1) || item["status"] != "APPROVED" || item["set_task_hash"] != fixLoginHash(t) {
		t.Errorf("batch-status item = %v, want index 1, APPROVED, set_task_hash %s", item, fixLoginHash(t))
	}
	if stub.batchBody["contributor_state_id"] != "state-1" {
		t.Errorf("contributor_state_id = %v, want state-1", stub.batchBody["contributor_state_id"])
	}
}

func TestProjectTaskMint_FailedTaskHashSubmitsNothing(t *testing.T) {
	stub, stderr, code := runMintFlow(t, `{"success":false,"results":[{"index":1,"success":false,"error":"Task is on chain; it cannot return to DRAFT or change its hash"}]}`)
	if code == 0 {
		t.Fatal("exit 0 although the task hash was not set")
	}
	for _, e := range stub.events {
		if e == "submit" || e == "register" {
			t.Fatalf("writes = %v: submitted although the task hash was not set", stub.events)
		}
	}
	if !strings.Contains(stderr, "task 1: Task is on chain") {
		t.Errorf("stderr does not name the failed task and the API's reason:\n%s", stderr)
	}
}
