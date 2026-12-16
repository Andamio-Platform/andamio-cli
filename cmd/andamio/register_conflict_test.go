package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Andamio-Platform/andamio-cli/internal/apierr"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/spf13/cobra"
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

// The deprecated create keeps --title optional. With nothing but the course
// ID there is nothing to update, so the 409 stands.
func TestCourseOwnerCreate_409WithNoFieldsKeepsTheConflict(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/course/owner/course/register", "/api/v2/course/owner/course/update")
	contract884Env(t, s.mux)

	cmd := registerTestCmd(t, map[string]string{"course-id": "c1"})
	err := runCourseOwnerCreate(cmd, nil)
	var conflict *apierr.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("error = %v, want the 409 as a conflict", err)
	}
	if s.updateHit {
		t.Error("called update with no fields to write")
	}
}

func projectRegisterTestCmd(t *testing.T, args map[string]string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{}
	for _, name := range []string{"project-id", "title", "description", "image-url", "video-url", "category", "tx-hash"} {
		cmd.Flags().String(name, "", "")
	}
	cmd.Flags().Bool("public", false, "")
	for k, v := range args {
		if err := cmd.Flags().Set(k, v); err != nil {
			t.Fatalf("set --%s: %v", k, err)
		}
	}
	cmd.SetContext(context.Background())
	return cmd
}

func TestProjectOwnerRegister_409UpdatesWithSameFields(t *testing.T) {
	s := newRegisterConflictServer(t, "/api/v2/project/owner/project/register", "/api/v2/project/owner/project/update")
	contract884Env(t, s.mux)

	cmd := projectRegisterTestCmd(t, map[string]string{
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

	cmd := projectRegisterTestCmd(t, map[string]string{"project-id": "p1", "title": "Build"})
	var runErr error
	stderr := captureStderr(t, func() { runErr = runProjectOwnerRegister(cmd, nil) })
	if runErr != nil {
		t.Fatalf("runProjectOwnerRegister: %v", runErr)
	}
	if !strings.Contains(stderr, "Project already registered") || !strings.Contains(stderr, "updated") {
		t.Errorf("stderr = %q, want it to say the project was already registered and was updated", stderr)
	}
}
