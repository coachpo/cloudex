package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func TestRetainedVolumePurgeAPI(t *testing.T) {
	ctx, db := t.Context(), newDB(t)
	handler := deletionAPI(t, db, nil, nil)
	host, _, serial := addDeletionAgent(t, db, "online")
	otherHost, _, _ := addDeletionAgent(t, db, "online")
	hostPath := "/hosts/" + host
	listPath := hostPath + "/retained-volumes"
	seed := func(name string, disk int64, purge bool) string {
		t.Helper()
		w := store.Workspace{ID: store.ID(), Name: name, HostID: host, Image: store.DefaultWorkspaceImage,
			Branch: "main", CPU: 500, Memory: 512, Disk: disk, Desired: "stopped"}
		create, err := db.Create(ctx, w, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.FinishOp(ctx, create, "stopped", &store.Container{ID: store.ID(), Generation: 1, Status: "stopped"}, ""); err != nil {
			t.Fatal(err)
		}
		op, err := db.Enqueue(ctx, w.ID, "delete", purge, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.FinishOp(ctx, op, "deleted", nil, ""); err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	reserved := seed("Reserved", 1024, false)
	zero := seed("Zero reservation", 0, false)
	purged := seed("Already purged", 512, true)
	list := func() map[string]store.RetainedVolumes {
		t.Helper()
		rows := hostDeletionData[[]store.RetainedVolumes](t, deletionRequest(handler, http.MethodGet, listPath, "", testOrigin, true))
		out := make(map[string]store.RetainedVolumes, len(rows))
		for _, row := range rows {
			out[row.WorkspaceID] = row
		}
		return out
	}
	rows := list()
	if len(rows) != 2 || rows[reserved].WorkspaceName != "Reserved" || rows[reserved].ReservedDiskBytes != 1024 ||
		rows[reserved].DeletedAt == "" || rows[zero].WorkspaceName != "Zero reservation" || rows[zero].ReservedDiskBytes != 0 {
		t.Fatalf("incorrect retained volume inventory: %+v", rows)
	}
	expectDeletionResponse(t, deletionRequest(handler, http.MethodGet, listPath, "", testOrigin, false), 401, "UNAUTHORIZED")
	request := func(host, workspace, confirm, key, origin string) *httptest.ResponseRecorder {
		path := "/hosts/" + host + "/retained-volumes/" + workspace + "/purge"
		return deletionRequestWithKey(handler, http.MethodPost, path, `{"confirm":"`+confirm+`"}`, origin, true, key)
	}
	expectDeletionResponse(t, request(otherHost, reserved, reserved, "", testOrigin), 404, "NOT_FOUND")
	expectDeletionResponse(t, request(host, purged, purged, "", testOrigin), 404, "NOT_FOUND")
	expectDeletionResponse(t, request(host, reserved, zero, "", testOrigin), 400, "INVALID_REQUEST")
	expectDeletionResponse(t, request(host, reserved, reserved, "", "https://other.example"), 403, "ORIGIN_REJECTED")
	if err := db.ExpireHostLease(ctx, host); err != nil {
		t.Fatal(err)
	}
	accepted := request(host, reserved, reserved, "first", testOrigin)
	location := accepted.Header().Get("Location")
	expectDeletionResponse(t, accepted, 202, "")
	if q := list()[reserved]; q.CleanupStatus != "queued" || !q.CleanupCanCancel || location != "/api/v1/operations/"+q.CleanupOperationID {
		t.Fatalf("offline cleanup should be listed as cancellable: %+v", q)
	}
	expectDeletionResponse(t, request(host, reserved, reserved, "second", testOrigin), 409, "WORKSPACE_BUSY")
	expectDeletionResponse(t, deletionRequest(handler, http.MethodDelete, hostPath, "", testOrigin, true), 409, "HOST_HAS_PENDING_OPERATIONS")
	cancel := func(location string) *httptest.ResponseRecorder {
		return deletionRequest(handler, http.MethodPost, strings.TrimPrefix(location, "/api/v1")+"/cancel", "", testOrigin, true)
	}
	cancelled := hostDeletionData[store.Operation](t, cancel(location))
	if cancelled.Status != "cancelled" || cancelled.Attempts != 0 {
		t.Fatalf("offline cancellation changed dispatch history: %+v", cancelled)
	}
	if q := list()[reserved]; q.CleanupStatus != "cancelled" || q.CleanupCanCancel || q.ReservedDiskBytes != 1024 {
		t.Fatalf("cancelled cleanup changed inventory or reservation: %+v", q)
	}
	if err := db.Heartbeat(ctx, host, serial, store.HostReport{Healthy: true, MaxOperations: 2, CPU: 4000, Memory: 8 << 30}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ClaimOp(ctx); !errors.Is(err, store.ErrMissing) {
		t.Fatalf("resuming the Host made cancelled cleanup claimable: %v", err)
	}
	claim := func(location string) store.Operation {
		t.Helper()
		o, w, err := db.ClaimOp(ctx)
		if err != nil || o.ID != strings.TrimPrefix(location, "/api/v1/operations/") || o.Type != store.PurgeRetainedVolumes || w.ID != reserved || w.HostID != host {
			t.Fatalf("purge dispatch lost its owning Host or Workspace: %+v, %+v, %v", o, w, err)
		}
		return o
	}
	finish := func(o store.Operation, message string) {
		t.Helper()
		if err := db.FinishOp(ctx, o, "", nil, message); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Workspace(ctx, reserved); !errors.Is(err, store.ErrMissing) {
			t.Fatalf("purge made deleted Workspace visible: %v", err)
		}
	}
	accepted = request(host, reserved, reserved, "second", testOrigin)
	location = accepted.Header().Get("Location")
	expectDeletionResponse(t, accepted, 202, "")
	claimed := claim(location)
	expectDeletionResponse(t, cancel(location), 409, "WORKSPACE_BUSY")
	if running := list()[reserved]; running.CleanupStatus != "running" || running.CleanupCanCancel {
		t.Fatalf("running cleanup appeared cancellable: %+v", running)
	}
	if err := db.RequeueOperations(ctx); err != nil {
		t.Fatal(err)
	}
	expectDeletionResponse(t, cancel(location), 409, "WORKSPACE_BUSY")
	if requeued := list()[reserved]; requeued.CleanupStatus != "queued" || requeued.CleanupCanCancel {
		t.Fatalf("previously dispatched cleanup appeared cancellable: %+v", requeued)
	}
	if replay := claim(location); replay.Attempts != claimed.Attempts+1 {
		t.Fatalf("requeued cleanup lost its dispatch history: %+v", replay)
	} else {
		finish(replay, "Docker did not confirm both volume removals")
	}
	if failed := list()[reserved]; failed.CleanupStatus != "failed" || failed.CleanupError == "" || failed.ReservedDiskBytes != 1024 {
		t.Fatalf("purge failure discarded the record or reservation: %+v", failed)
	}
	retry := request(host, reserved, reserved, "third", testOrigin)
	location = retry.Header().Get("Location")
	expectDeletionResponse(t, retry, 202, "")
	finish(claim(location), "")
	if rows := list(); len(rows) != 1 || rows[zero].WorkspaceID != zero {
		t.Fatalf("purge removed incorrect inventory entries: %+v", rows)
	}
	capacity, err := db.Host(ctx, host)
	if err != nil || capacity.Reserved.Disk != 0 {
		t.Fatalf("successful purge did not release disk reservation: %+v, %v", capacity.Reserved, err)
	}
	replay := request(host, reserved, reserved, "third", testOrigin)
	if got := replay.Header().Get("Location"); got != location {
		t.Fatalf("idempotent purge replay changed the operation: %q, want %q", got, location)
	}
	expectDeletionResponse(t, replay, 202, "")
	expectDeletionResponse(t, request(host, reserved, reserved, "fourth", testOrigin), 404, "NOT_FOUND")
}
