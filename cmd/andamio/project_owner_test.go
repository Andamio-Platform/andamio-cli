package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/spf13/cobra"
)

// The Andamio API removed POST /v2/project/owner/project/create; register is
// the only route that gives an on-chain project its off-chain record. The
// deprecated 'project owner create' keeps working by registering, the way
// 'course owner create' does.

// projectRegisterTestCmd carries the flags registerProject reads, without
// touching the package-level commands' flag state.
func projectRegisterTestCmd(t *testing.T, args map[string]string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{}
	for _, name := range []string{"project-id", "title", "description", "image-url", "video-url", "category", "pending-tx-hash"} {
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

func captureProjectRegister(t *testing.T) (*http.ServeMux, *map[string]interface{}, *bool) {
	t.Helper()
	body := map[string]interface{}{}
	var createHit bool
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/project/owner/project/register", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"project_id":"p1"}`))
	})
	mux.HandleFunc("/api/v2/project/owner/project/create", func(w http.ResponseWriter, r *http.Request) { createHit = true })
	return mux, &body, &createHit
}

func TestProjectOwnerCreate_RegistersWithoutPendingTxHash(t *testing.T) {
	mux, body, createHit := captureProjectRegister(t)
	contract884Env(t, mux)

	cmd := projectRegisterTestCmd(t, map[string]string{"project-id": "p1", "pending-tx-hash": "tx1", "title": "Community"})
	if err := runProjectOwnerCreate(cmd, nil); err != nil {
		t.Fatalf("runProjectOwnerCreate: %v", err)
	}
	if *createHit {
		t.Error("called the removed create route")
	}
	if _, ok := (*body)["pending_tx_hash"]; ok {
		t.Error("sent pending_tx_hash, which the API no longer takes")
	}
	if (*body)["title"] != "Community" || (*body)["project_id"] != "p1" {
		t.Errorf("register body = %v, want project_id p1 and title Community", *body)
	}
}

func TestProjectOwnerCreate_TitleStaysOptional(t *testing.T) {
	mux, body, _ := captureProjectRegister(t)
	contract884Env(t, mux)

	cmd := projectRegisterTestCmd(t, map[string]string{"project-id": "p1"})
	if err := runProjectOwnerCreate(cmd, nil); err != nil {
		t.Fatalf("create without --title must still run, as it did before: %v", err)
	}
	if _, ok := (*body)["title"]; ok {
		t.Error("sent an empty title")
	}
}

// Scripts that pass --pending-tx-hash must not fail with "unknown flag", and
// scripts that leave it out must not fail with "required flag".
func TestProjectOwnerCreate_PendingTxHashDeprecatedNotRequired(t *testing.T) {
	if projectOwnerCreateCmd.Deprecated == "" {
		t.Error("project owner create is not marked deprecated")
	}
	f := projectOwnerCreateCmd.Flags().Lookup("pending-tx-hash")
	if f == nil {
		t.Fatal("project owner create no longer accepts --pending-tx-hash")
	}
	if f.Deprecated == "" {
		t.Error("--pending-tx-hash is not marked deprecated")
	}
	if _, required := f.Annotations[cobra.BashCompOneRequiredFlag]; required {
		t.Error("--pending-tx-hash is still required")
	}
}

func TestProjectOwnerRegister_StillRequiresTitle(t *testing.T) {
	mux, _, _ := captureProjectRegister(t)
	contract884Env(t, mux)

	cmd := projectRegisterTestCmd(t, map[string]string{"project-id": "p1"})
	if err := runProjectOwnerRegister(cmd, nil); err == nil {
		t.Error("register without a title must still be refused")
	}
}
