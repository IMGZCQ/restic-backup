package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestFailedJobWithoutCommandOutputGetsDiagnosticLog(t *testing.T) {
	manager, err := newJobManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	finished := make(chan jobView, 1)
	_, err = manager.start(
		"repo-1",
		"backup",
		func(context.Context, string) (jobOutcome, error) {
			return jobOutcome{}, errors.New("failed before restic produced output")
		},
		func(view jobView) {
			finished <- view
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case view := <-finished:
		if view.Status != jobFailed {
			t.Fatalf("status = %q, want %q", view.Status, jobFailed)
		}
		if len(view.Logs) != 1 {
			t.Fatalf("logs = %#v, want one diagnostic entry", view.Logs)
		}
		if !strings.Contains(view.Logs[0], "failed before restic produced output") {
			t.Fatalf("diagnostic log = %q", view.Logs[0])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("job did not finish")
	}
}
