package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// draftStub serves the three routes return-to-draft calls, for one project
// whose tasks are taskList, and records the batch-status request body.
func draftStub(t *testing.T, taskList, batchAnswer string) (url string, batchBody *string) {
	t.Helper()
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/project/manager/projects/list":
			_, _ = w.Write([]byte(`{"data":[{"project_id":"proj-1","contributor_state_id":"state-1","content":{"title":"P"}}]}`))
		case "/api/v2/project/manager/tasks/list":
			_, _ = w.Write([]byte(`{"data":` + taskList + `}`))
		case taskBatchStatusPath:
			raw, _ := io.ReadAll(r.Body)
			body = string(raw)
			_, _ = w.Write([]byte(batchAnswer))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &body
}

func runReturnToDraft(t *testing.T, url, index string) (stdout, stderr string, code int) {
	t.Helper()
	return runCLIWithJWT(t, buildTestBinary(t), url, jwtWithExp(time.Now().Add(time.Hour)), nil,
		"project", "task", "return-to-draft", index, "--project-id", "proj-1", "--output", "json")
}

// A task removed on chain is left APPROVED. Returning it sends DRAFT for that
// index alone, with no hash, and reports the new status.
func TestReturnToDraft_RemovedTask(t *testing.T) {
	url, body := draftStub(t,
		`[{"task_status":"ON_CHAIN","task_hash":"chain-only"},{"task_index":3,"task_status":"APPROVED","task_hash":"h"}]`,
		`{"results":[{"index":3,"success":true}]}`)
	stdout, stderr, code := runReturnToDraft(t, url, "3")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal([]byte(*body), &sent); err != nil {
		t.Fatalf("batch-status body %q: %v", *body, err)
	}
	if sent["contributor_state_id"] != "state-1" {
		t.Errorf("contributor_state_id = %v", sent["contributor_state_id"])
	}
	tasks, _ := sent["tasks"].([]interface{})
	if len(tasks) != 1 {
		t.Fatalf("tasks = %v, want one", sent["tasks"])
	}
	item, _ := tasks[0].(map[string]interface{})
	if item["index"] != float64(3) || item["status"] != "DRAFT" {
		t.Errorf("item = %v, want index 3 and DRAFT", item)
	}
	if _, sentHash := item["set_task_hash"]; sentHash {
		t.Errorf("item = %v, want no set_task_hash: the API refuses an empty one", item)
	}
	var got returnToDraftResult
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout %q: %v", stdout, err)
	}
	if got != (returnToDraftResult{ProjectID: "proj-1", TaskIndex: 3, TaskStatus: "DRAFT"}) {
		t.Errorf("result = %+v", got)
	}
}

// A task the command would not change is refused before anything is written.
func TestReturnToDraft_RefusesBeforeWriting(t *testing.T) {
	cases := []struct {
		name, tasks, index, want string
		code                     int
	}{
		{"still on chain", `[{"task_index":3,"task_status":"ON_CHAIN"}]`, "3", "is on chain", 6},
		{"on chain and expired", `[{"task_index":3,"task_status":"EXPIRED"}]`, "3", "is on chain", 6},
		{"already a draft", `[{"task_index":3,"task_status":"DRAFT"}]`, "3", "already a draft", 6},
		{"no such task", `[{"task_index":3,"task_status":"APPROVED"}]`, "4", "not found", 2},
		{"index 0 is not a chain-only task", `[{"task_status":"APPROVED"}]`, "0", "not found", 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url, body := draftStub(t, tc.tasks, `{"results":[{"index":3,"success":true}]}`)
			stdout, stderr, code := runReturnToDraft(t, url, tc.index)
			if code != tc.code || !strings.Contains(stdout+stderr, tc.want) {
				t.Errorf("exit %d, output %s%s; want exit %d and %q", code, stdout, stderr, tc.code, tc.want)
			}
			if *body != "" {
				t.Errorf("batch-status was called with %s, want no write", *body)
			}
		})
	}
}

// The API has the last word: a task it finds on chain, or an answer the CLI
// cannot read, is never reported as returned.
func TestReturnToDraft_APIRefusal(t *testing.T) {
	cases := []struct {
		name, answer, want string
	}{
		{"refused with a reason", `{"results":[{"index":3,"success":false,"error":"Task is on chain"}]}`, "Task is on chain"},
		{"no result", `{"results":[]}`, "its status is unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := draftStub(t, `[{"task_index":3,"task_status":"APPROVED"}]`, tc.answer)
			stdout, stderr, code := runReturnToDraft(t, url, "3")
			if code == 0 || !strings.Contains(stdout+stderr, tc.want) {
				t.Errorf("exit %d, output %s%s; want a failure containing %q", code, stdout, stderr, tc.want)
			}
		})
	}
}
