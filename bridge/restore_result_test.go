package main

import "testing"

func TestBuildRestoreResultSeparatesSelectedPathsFromProcessedEntries(t *testing.T) {
	result := buildRestoreResult(
		"/restore",
		"/restore",
		"always",
		false,
		1,
		map[string]any{
			"files_restored": 3,
			"bytes_restored": 2048,
		},
		0,
		nil,
	)

	if got := intFromJSON(result["restored"]); got != 3 {
		t.Fatalf("restored = %d, want 3", got)
	}
	if got := intFromJSON(result["selectedPaths"]); got != 1 {
		t.Fatalf("selectedPaths = %d, want 1", got)
	}
}

func TestBuildRestoreResultReportsSkippedFilesWhenResticProvidesThem(t *testing.T) {
	result := buildRestoreResult(
		"/restore",
		"/restore",
		"if-newer",
		false,
		1,
		map[string]any{
			"files_restored": 2,
			"files_skipped":  1,
			"bytes_restored": 1024,
		},
		0,
		nil,
	)

	if got := intFromJSON(result["skipped"]); got != 1 {
		t.Fatalf("skipped = %d, want 1", got)
	}
	if reported, _ := result["skippedReported"].(bool); !reported {
		t.Fatal("skippedReported = false, want true")
	}
}
