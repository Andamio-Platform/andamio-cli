package main

import (
	"context"
	"fmt"
	"testing"
)

// addSLTImport is a DRAFT module that has three SLTs, each with a lesson,
// imported with a fourth SLT and its lesson added locally.
func addSLTImport(localSLTs int) (*ImportData, *ExistingModuleData) {
	data := &ImportData{Title: "Module", ModuleCode: "101"}
	for i := 1; i <= localSLTs; i++ {
		data.SLTs = append(data.SLTs, fmt.Sprintf("SLT %d", i))
		data.Lessons = append(data.Lessons, LessonImport{
			Index:      i,
			Title:      fmt.Sprintf("Lesson %d", i),
			TiptapJSON: map[string]interface{}{"type": "doc", "content": []interface{}{}},
		})
	}
	existing := &ExistingModuleData{
		Status:   "DRAFT",
		SLTCount: 3,
		Lessons:  map[int]map[string]interface{}{},
	}
	for i := 1; i <= 3; i++ {
		existing.Lessons[i] = map[string]interface{}{"title": fmt.Sprintf("Lesson %d", i)}
	}
	return data, existing
}

func addSLTPayload(t *testing.T, data *ImportData, existing *ExistingModuleData) map[string]interface{} {
	t.Helper()
	resp, err := updateModuleContent(context.Background(), nil, "course-1", data, existing, false, true, false)
	if err != nil {
		t.Fatalf("updateModuleContent: %v", err)
	}
	return resp["payload"].(map[string]interface{})
}

// Adding an SLT to a module that already has SLTs: the existing ones are
// updated by index, and the added one is sent without slt_index so the API
// creates it. Sending slt_index 4 made the API ignore it.
func TestUpdateModuleContent_AddedSLTSentWithoutIndex(t *testing.T) {
	data, existing := addSLTImport(4)
	slts := addSLTPayload(t, data, existing)["slts"].([]map[string]interface{})
	if len(slts) != 4 {
		t.Fatalf("got %d SLTs, want 4", len(slts))
	}
	for i := 0; i < 3; i++ {
		if slts[i]["slt_index"] != i+1 {
			t.Errorf("SLT %d: slt_index = %v, want %d", i+1, slts[i]["slt_index"], i+1)
		}
	}
	if idx, ok := slts[3]["slt_index"]; ok {
		t.Errorf("added SLT 4 must be sent without slt_index, got %v", idx)
	}
}

// The lesson for the added SLT goes in the same request instead of being
// skipped as beyond the module's SLT count.
func TestUpdateModuleContent_LessonForAddedSLTSent(t *testing.T) {
	data, existing := addSLTImport(4)
	lessons := addSLTPayload(t, data, existing)["lessons"].([]map[string]interface{})
	if len(lessons) != 4 {
		t.Fatalf("got %d lessons, want 4", len(lessons))
	}
	if lessons[3]["slt_index"] != 4 {
		t.Errorf("lesson 4: slt_index = %v, want 4", lessons[3]["slt_index"])
	}
}

// With SLTs locked the module keeps its SLTs, so a lesson beyond them is
// still skipped and no SLTs are sent.
func TestUpdateModuleContent_LockedSLTsSkipLessonBeyondCount(t *testing.T) {
	data, existing := addSLTImport(4)
	existing.Status = "ON_CHAIN"
	resp, err := updateModuleContent(context.Background(), nil, "course-1", data, existing, true, true, false)
	if err != nil {
		t.Fatalf("updateModuleContent: %v", err)
	}
	payload := resp["payload"].(map[string]interface{})
	if _, ok := payload["slts"]; ok {
		t.Error("locked SLTs must not be sent")
	}
	if lessons := payload["lessons"].([]map[string]interface{}); len(lessons) != 3 {
		t.Errorf("got %d lessons, want 3 (lesson 4 has no SLT)", len(lessons))
	}
}

// An unchanged re-import still sends every SLT with its index.
func TestUpdateModuleContent_UnchangedSLTsKeepIndexes(t *testing.T) {
	data, existing := addSLTImport(3)
	slts := addSLTPayload(t, data, existing)["slts"].([]map[string]interface{})
	for i, slt := range slts {
		if slt["slt_index"] != i+1 {
			t.Errorf("SLT %d: slt_index = %v, want %d", i+1, slt["slt_index"], i+1)
		}
	}
}

func TestCheckAddedSLTsCreated(t *testing.T) {
	cases := []struct {
		name             string
		dryRun           bool
		sltsLocked       bool
		existingSLTCount int
		newSLTCount      int
		changes          map[string]interface{}
		wantErr          bool
	}{
		{
			name:             "added SLT not created: guard fires (20 Nov container run)",
			existingSLTCount: 3,
			newSLTCount:      4,
			changes:          map[string]interface{}{"slts_created": float64(0), "slts_updated": float64(0)},
			wantErr:          true,
		},
		{
			name:             "added SLT created",
			existingSLTCount: 3,
			newSLTCount:      4,
			changes:          map[string]interface{}{"slts_created": float64(1)},
		},
		{
			name:             "two added, one created: guard fires",
			existingSLTCount: 3,
			newSLTCount:      5,
			changes:          map[string]interface{}{"slts_created": float64(1)},
			wantErr:          true,
		},
		{
			name:             "no SLT added",
			existingSLTCount: 3,
			newSLTCount:      3,
			changes:          map[string]interface{}{},
		},
		{
			name:             "fresh module: checkSilentSLTFailure's case",
			existingSLTCount: 0,
			newSLTCount:      3,
			changes:          map[string]interface{}{},
		},
		{
			name:             "dry-run",
			dryRun:           true,
			existingSLTCount: 3,
			newSLTCount:      4,
			changes:          map[string]interface{}{},
		},
		{
			name:             "SLTs locked",
			sltsLocked:       true,
			existingSLTCount: 3,
			newSLTCount:      4,
			changes:          map[string]interface{}{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkAddedSLTsCreated(tc.dryRun, tc.sltsLocked, tc.existingSLTCount, tc.newSLTCount, tc.changes)
			if tc.wantErr && err == nil {
				t.Error("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("expected nil, got: %v", err)
			}
		})
	}
}
