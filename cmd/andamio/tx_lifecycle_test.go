package main

import "testing"

// A project credential claim's registration metadata carries no task_hash.
//
// The claim's request body names no task, and the Andamio API no longer reads
// one for it. The CLI used to look one up from the contributor's commitments
// (the project's first ACCEPTED commitment, or any chain-only one, or the
// project's first task). Commitment lists are built from chain and include
// accepted, rewarded and left rows, so that lookup could name another task.
// It must not come back: even a body that happens to carry a task_hash is not
// the claim's task.
func TestExtractTaskHash_CredentialClaimNamesNoTask(t *testing.T) {
	for _, body := range []map[string]interface{}{
		{"project_id": "proj-1", "alias": "contributor-01"},
		{"project_id": "proj-1", "task_hash": "some-task"},
	} {
		if got := extractTaskHash(body, "project_credential_claim"); got != "" {
			t.Errorf("body %v: task hash = %q, want none for a credential claim", body, got)
		}
	}
}

// The body-carried types copy the task_hash their own request names: the task
// being committed to or assessed, not a lookup.
func TestExtractTaskHash_BodyCarriedTypes(t *testing.T) {
	for _, txType := range []string{"project_join", "task_submit", "task_assess"} {
		t.Run(txType, func(t *testing.T) {
			body := map[string]interface{}{"task_hash": "from-body", "project_id": "proj-1"}
			if got := extractTaskHash(body, txType); got != "from-body" {
				t.Errorf("task hash = %q, want %q", got, "from-body")
			}
			if got := extractTaskHash(map[string]interface{}{"project_id": "proj-1"}, txType); got != "" {
				t.Errorf("task hash = %q, want empty string when the body names no task", got)
			}
		})
	}
}

func TestExtractTaskHash_UnknownTypeAndMalformedBody(t *testing.T) {
	if got := extractTaskHash(map[string]interface{}{"task_hash": "x"}, "course_create"); got != "" {
		t.Errorf("task hash = %q, want empty string for an unrelated tx type", got)
	}
	if got := extractTaskHash("not-a-map", "project_join"); got != "" {
		t.Errorf("task hash = %q, want empty string for a non-map body", got)
	}
}
