package httpapi

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/control"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func TestOperationsInFlightIncludesEntriesOutsideRecentHistory(t *testing.T) {
	ctx, db := t.Context(), newDB(t)
	a := newTestAPI(t, &control.Control{Store: db})
	const summaryPath = "/operations/summary"
	a.call(http.MethodGet, summaryPath, nil, http.StatusUnauthorized, nil)
	a.login()

	create := func(name string) store.Operation {
		t.Helper()
		w := store.Workspace{ID: store.ID(), Name: name, Image: "fixture", Branch: "main",
			CPU: 500, Memory: 512, Desired: "stopped"}
		op, err := db.Create(ctx, w, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		return op
	}
	finish := func(op store.Operation, state, message string) {
		t.Helper()
		var container *store.Container
		if op.Type == "create" && message == "" {
			container = &store.Container{ID: store.ID(), Generation: 1, Status: "stopped"}
		}
		if err := db.FinishOp(ctx, op, state, container, message); err != nil {
			t.Fatal(err)
		}
	}

	first := create("Older running operation")
	running, _, err := db.ClaimOp(ctx)
	if err != nil || running.ID != first.ID || running.Status != "running" {
		t.Fatalf("claim older operation: %+v, %v", running, err)
	}
	retained := create("Retained workspace")
	finish(retained, "stopped", "")
	deletion, err := db.Enqueue(ctx, retained.WorkspaceID, "delete", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	finish(deletion, "deleted", "")
	queued, err := db.EnqueueRetainedVolumePurge(ctx, store.LocalHostID, retained.WorkspaceID, "", "")
	if err != nil {
		t.Fatal(err)
	}

	for i := range 100 {
		op := create(fmt.Sprintf("Recent operation %d", i))
		switch i % 3 {
		case 0:
			finish(op, "stopped", "")
		case 1:
			finish(op, "error", "fixture failure")
		case 2:
			if err := db.CancelOp(ctx, op.ID); err != nil {
				t.Fatal(err)
			}
		}
	}

	var recent []store.Operation
	a.call(http.MethodGet, "/operations", nil, http.StatusOK, &recent)
	if len(recent) != 100 {
		t.Fatalf("recent operations: %d, want 100", len(recent))
	}
	for _, op := range recent {
		if op.ID == running.ID || op.ID == queued.ID {
			t.Fatalf("recent operations unexpectedly include the older operation %+v", op)
		}
	}
	checkCount := func(want int) {
		t.Helper()
		var summary struct {
			InFlight *int `json:"in_flight"`
		}
		a.call(http.MethodGet, summaryPath, nil, http.StatusOK, &summary)
		if summary.InFlight == nil {
			t.Fatal("summary did not return in_flight")
		}
		if got := *summary.InFlight; got != want {
			t.Fatalf("in-flight operations: %d, want %d", got, want)
		}
	}
	checkCount(2)
	finish(running, "stopped", "")
	a.call(http.MethodPost, "/operations/"+queued.ID+"/cancel", nil, http.StatusOK, nil)
	checkCount(0)
}
