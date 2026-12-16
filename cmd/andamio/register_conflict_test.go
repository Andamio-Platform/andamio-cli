package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Andamio-Platform/andamio-cli/internal/apierr"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
)

// =============================================================================
// register → 409 → update
// =============================================================================
//
// The course and project records are created through the owner register
// route after the create transaction confirms. Against an API that still
// writes the record from the transaction's registration metadata, register
// answers 409 (already registered); the CLI then writes the same fields
// through the update route, so the flow works on both sides of that change.

type registerConflictServer struct {
	mux          *http.ServeMux
	updateBody   map[string]interface{}
	updateHit    bool
	updateStatus int
}

func newRegisterConflictServer(t *testing.T, registerPath, updatePath string) *registerConflictServer {
	t.Helper()
	s := &registerConflictServer{mux: http.NewServeMux(), updateStatus: http.StatusOK}
	s.mux.HandleFunc(registerPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"already registered"}`))
	})
	s.mux.HandleFunc(updatePath, func(w http.ResponseWriter, r *http.Request) {
		s.updateHit = true
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &s.updateBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.updateStatus)
		if s.updateStatus == http.StatusOK {
			_, _ = w.Write([]byte(`{"updated":true}`))
		} else {
			_, _ = w.Write([]byte(`{"error":"update failed"}`))
		}
	})
	return s
}

func (s *registerConflictServer) updateData(t *testing.T) map[string]interface{} {
	t.Helper()
	data, ok := s.updateBody["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("update body has no data object: %v", s.updateBody)
	}
	return data
}

func TestCourseOwnerRegister_409UpdatesWithSameFields(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	contract884Env(t, s.mux)

	cmd := registerTestCmd(t, map[string]string{
		"course-id": "c1", "title": "Intro", "description": "D", "image-url": "https://i",
		"video-url": "https://v", "category": "cat", "public": "true",
	})
	if err := runCourseOwnerRegister(cmd, nil); err != nil {
		t.Fatalf("register after a 409 must succeed through update: %v", err)
	}
	if !s.updateHit {
		t.Fatal("did not call the update route after the 409")
	}
	if s.updateBody["course_id"] != "c1" {
		t.Errorf("update course_id = %v, want c1", s.updateBody["course_id"])
	}
	data := s.updateData(t)
	want := map[string]interface{}{
		"title": "Intro", "description": "D", "image_url": "https://i",
		"video_url": "https://v", "category": "cat", "is_public": true,
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("update data[%s] = %v, want %v", k, data[k], v)
		}
	}
	if _, ok := data["course_id"]; ok {
		t.Error("update data repeats course_id")
	}
}

func TestCourseOwnerRegister_409SaysSoOnStderrInTextMode(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	contract884Env(t, s.mux)
	prev := output.GetFormat()
	_ = output.SetFormat("text")
	t.Cleanup(func() { _ = output.SetFormat(string(prev)) })

	cmd := registerTestCmd(t, map[string]string{"course-id": "c1", "title": "Intro"})
	var runErr error
	stderr := captureStderr(t, func() { runErr = runCourseOwnerRegister(cmd, nil) })
	if runErr != nil {
		t.Fatalf("runCourseOwnerRegister: %v", runErr)
	}
	if !strings.Contains(stderr, "already registered") || !strings.Contains(stderr, "updated") {
		t.Errorf("stderr = %q, want it to say the course was already registered and was updated", stderr)
	}
}

func TestCourseOwnerRegister_409ThenUpdateFailureIsAnError(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	s.updateStatus = http.StatusForbidden
	contract884Env(t, s.mux)

	cmd := registerTestCmd(t, map[string]string{"course-id": "c1", "title": "Intro"})
	err := runCourseOwnerRegister(cmd, nil)
	if err == nil {
		t.Fatal("a failed update after the 409 must be an error")
	}
	var auth *apierr.AuthError
	if !errors.As(err, &auth) {
		t.Errorf("error = %v (%T), want the update's 403 to surface as an auth error", err, err)
	}
}

func TestProjectOwnerRegister_409UpdatesWithSameFields(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/project/owner/project/register", "/api/v2/project/owner/project/update")
	contract884Env(t, s.mux)

	cmd := registerTestCmd(t, map[string]string{
		"project-id": "p1", "title": "Build", "description": "D", "image-url": "https://i",
		"video-url": "https://v", "category": "cat", "public": "true", "tx-hash": "tx1",
	})
	if err := runProjectOwnerRegister(cmd, nil); err != nil {
		t.Fatalf("register after a 409 must succeed through update: %v", err)
	}
	if !s.updateHit {
		t.Fatal("did not call the update route after the 409")
	}
	if s.updateBody["project_id"] != "p1" {
		t.Errorf("update project_id = %v, want p1", s.updateBody["project_id"])
	}
	data := s.updateData(t)
	want := map[string]interface{}{
		"title": "Build", "description": "D", "image_url": "https://i",
		"video_url": "https://v", "category": "cat", "is_public": true,
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("update data[%s] = %v, want %v", k, data[k], v)
		}
	}
	for _, k := range []string{"project_id", "tx_hash"} {
		if _, ok := data[k]; ok {
			t.Errorf("update data carries %s", k)
		}
	}
}

func TestProjectOwnerRegister_409SaysSoOnStderrInTextMode(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/project/owner/project/register", "/api/v2/project/owner/project/update")
	contract884Env(t, s.mux)
	prev := output.GetFormat()
	_ = output.SetFormat("text")
	t.Cleanup(func() { _ = output.SetFormat(string(prev)) })

	cmd := registerTestCmd(t, map[string]string{"project-id": "p1", "title": "Build"})
	var runErr error
	stderr := captureStderr(t, func() { runErr = runProjectOwnerRegister(cmd, nil) })
	if runErr != nil {
		t.Fatalf("runProjectOwnerRegister: %v", runErr)
	}
	if !strings.Contains(stderr, "Project already registered") || !strings.Contains(stderr, "updated") {
		t.Errorf("stderr = %q, want it to say the project was already registered and was updated", stderr)
	}
}

// In JSON mode the update response is the command's output, and stderr
// carries no notice.
func TestCourseOwnerRegister_409InJSONModePrintsTheUpdateResponse(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	contract884Env(t, s.mux)

	cmd := registerTestCmd(t, map[string]string{"course-id": "c1", "title": "Intro"})
	var runErr error
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() { runErr = runCourseOwnerRegister(cmd, nil) })
	})
	if runErr != nil {
		t.Fatalf("runCourseOwnerRegister: %v", runErr)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v (%q)", err, stdout)
	}
	if got["updated"] != true {
		t.Errorf("stdout = %v, want the update response", got)
	}
	if strings.TrimSpace(stderr) != "" {
		t.Errorf("stderr = %q, want nothing in JSON mode", stderr)
	}
}

// Only a 409 falls back to update; any other register error is returned as is.
func TestRegister_NonConflictErrorDoesNotUpdate(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		updateHit := false
		mux := http.NewServeMux()
		mux.HandleFunc("/api/v2/course/owner/course/register", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"no"}`))
		})
		mux.HandleFunc("/api/v2/course/owner/course/update", func(w http.ResponseWriter, r *http.Request) { updateHit = true })
		contract884Env(t, mux)

		cmd := registerTestCmd(t, map[string]string{"course-id": "c1", "title": "Intro"})
		err := runCourseOwnerRegister(cmd, nil)
		if err == nil {
			t.Fatalf("status %d: want an error", status)
		}
		if strings.Contains(err.Error(), "already registered") {
			t.Errorf("status %d: error = %v, want the register error, not the update wrapper", status, err)
		}
		var conflict *apierr.ConflictError
		if errors.As(err, &conflict) {
			t.Errorf("status %d: error is a conflict", status)
		}
		if updateHit {
			t.Errorf("status %d: called the update route", status)
		}
	}
}

func TestProjectOwnerRegister_CreatesTheRecord(t *testing.T) {
	var body map[string]interface{}
	updateHit := false
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/project/owner/project/register", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"project_id":"p1"}`))
	})
	mux.HandleFunc("/api/v2/project/owner/project/update", func(w http.ResponseWriter, r *http.Request) { updateHit = true })
	contract884Env(t, mux)
	_ = output.SetFormat("text")

	cmd := registerTestCmd(t, map[string]string{"project-id": "p1", "title": "Build", "tx-hash": "tx1"})
	var runErr error
	stderr := captureStderr(t, func() { runErr = runProjectOwnerRegister(cmd, nil) })
	if runErr != nil {
		t.Fatalf("runProjectOwnerRegister: %v", runErr)
	}
	if body["project_id"] != "p1" || body["title"] != "Build" || body["tx_hash"] != "tx1" {
		t.Errorf("register body = %v, want project_id, title and tx_hash", body)
	}
	if updateHit {
		t.Error("called the update route after a successful register")
	}
	if !strings.Contains(stderr, "Project registered.") {
		t.Errorf("stderr = %q, want \"Project registered.\"", stderr)
	}
}

// The deprecated create keeps --title optional. Given only the course ID, a
// 409 still goes to update (with no fields) and the notice says nothing changed.
func TestCourseOwnerCreate_409WithNoFieldsSaysNothingUpdated(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	contract884Env(t, s.mux)
	_ = output.SetFormat("text")

	cmd := registerTestCmd(t, map[string]string{"course-id": "c1"})
	var runErr error
	stderr := captureStderr(t, func() { runErr = runCourseOwnerCreate(cmd, nil) })
	if runErr != nil {
		t.Fatalf("runCourseOwnerCreate: %v", runErr)
	}
	if len(s.updateData(t)) != 0 {
		t.Errorf("update data = %v, want empty", s.updateData(t))
	}
	if !strings.Contains(stderr, "nothing updated") {
		t.Errorf("stderr = %q, want it to say nothing was updated", stderr)
	}
}
