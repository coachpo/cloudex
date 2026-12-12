package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coachpo/cloudex/apps/api/internal/codexgateway"
	"github.com/coachpo/cloudex/apps/api/internal/codexupstream"
	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func TestWorkspaceInitialGrantAndReplay(t *testing.T) {
	for _, channel := range []string{codexupstream.ChannelCodex, codexupstream.ChannelChatGPT} {
		t.Run(channel, func(t *testing.T) {
			fixture := newGatewayFixture(t, channel, fixtureFault{})
			console, service := newGrantTestConsole(t, manualCallbackRedirect, fixture.adapter())
			path, query := browserAuthorizationForTest(t, console, fixture)
			console.call(console.owner, http.MethodPost, path+"/callback", callbackPayload(manualCallbackRedirect, query), http.StatusNoContent)
			grant := deviceData[store.Grant](t, console.call(console.owner, http.MethodPost, path+"/confirm", nil, http.StatusOK))
			ctx := t.Context()
			if err := console.store.SetLocalHostCertificate(ctx, "fixture"); err != nil {
				t.Fatal(err)
			}
			report := store.HostReport{Healthy: true, MaxOperations: 1, CPU: 4000, Memory: 8 << 30,
				Images: []store.ImageStatus{{Image: store.DefaultWorkspaceImage, Ready: true}}}
			if err := console.store.Heartbeat(ctx, store.LocalHostID, "fixture", report); err != nil {
				t.Fatal(err)
			}
			type receipt struct {
				Workspace string `json:"workspace_id"`
				Operation string `json:"operation_id"`
			}
			create := func(key, name, grantID string, want int) receipt {
				t.Helper()
				payload, err := json.Marshal(map[string]any{
					"name": name, "grant_id": grantID, "placement": map[string]string{"type": "manual", "host_id": store.LocalHostID},
				})
				if err != nil {
					t.Fatal(err)
				}
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/workspaces", bytes.NewReader(payload))
				r.Header.Set("Origin", "https://console.example.test")
				r.Header.Set("Idempotency-Key", key)
				r.AddCookie(console.owner)
				w := httptest.NewRecorder()
				console.api.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("create: HTTP %d, want %d", w.Code, want)
				}
				if want != http.StatusAccepted {
					return receipt{}
				}
				got := deviceData[receipt](t, w)
				if got.Workspace == "" || got.Operation == "" || w.Header().Get("Location") != "/api/v1/operations/"+got.Operation {
					t.Fatal("incomplete creation receipt")
				}
				return got
			}
			cancelled := create("cancel", "project", grant.ID, http.StatusAccepted)
			console.call(console.owner, http.MethodPost, "/operations/"+cancelled.Operation+"/cancel", nil, http.StatusOK)
			if refs, err := console.store.GrantWorkspaces(ctx, grant.ID); err != nil || len(refs) != 0 {
				t.Fatalf("cancelled creation kept grant references: %v", err)
			}
			first := create("first", "project", grant.ID, http.StatusAccepted)
			binding := func() codexgateway.BindingView {
				return deviceData[codexgateway.BindingView](t, console.call(console.owner, http.MethodGet,
					"/workspaces/"+first.Workspace+"/grant-binding", nil, http.StatusOK))
			}
			if b := binding(); b.GrantID != grant.ID || b.BindingRevision != 1 || b.Readiness != "pending" {
				t.Fatalf("unexpected initial binding: %+v", b)
			}
			create("first", "project", "", http.StatusConflict)
			op, _, err := console.store.ClaimOp(ctx)
			if err != nil || op.ID != first.Operation {
				t.Fatalf("could not dispatch the bound creation: %v", err)
			}
			// Simulate the Host reporting a running container and confirming installation.
			info := runtime.Container{ID: "synthetic-container", State: "running", StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
			workspace := finishAcceptanceWorkspace(t, ctx, console.store, op, info)
			installed := &acceptanceCredential{}
			if err := service.ReconcileGateway(ctx, workspace, info, installed); err != nil {
				t.Fatal(err)
			}
			if b := binding(); b.Readiness != "ready" || installed.confirmation.GrantID != grant.ID || installed.confirmation.BindingRevision != 1 {
				t.Fatalf("initial grant did not become ready: %+v", b)
			}
			admission, err := service.Admit(ctx, installed.token)
			if err != nil {
				t.Fatal(err)
			}
			defer admission.Release()
			console.call(console.owner, http.MethodPost, "/grants/"+grant.ID+"/disconnect", nil, http.StatusOK)
			if admission.Context.Err() == nil {
				t.Fatal("disconnect did not revoke the running instance")
			}
			if replay := create("first", "project", grant.ID, http.StatusAccepted); replay != first {
				t.Fatal("replay did not recover the original receipt")
			}
			create("second", "other", grant.ID, http.StatusUnauthorized)
			if b := binding(); b.GrantID != grant.ID || b.Readiness != "unavailable" {
				t.Fatalf("disconnect silently changed the binding: %+v", b)
			}
			host, err := console.store.Host(ctx, store.LocalHostID)
			if err != nil || host.Reserved.CPU != 2000 || host.Reserved.Memory != 4<<30 {
				t.Fatalf("unexpected reservation after replay/rejection: %+v %v", host.Reserved, err)
			}
			ops := deviceData[[]store.Operation](t, console.call(console.owner, http.MethodGet, "/workspaces/"+first.Workspace+"/operations", nil, http.StatusOK))
			if len(ops) != 1 || ops[0].ID != first.Operation || ops[0].WorkspaceID != first.Workspace {
				t.Fatal("replay or rejection created additional work")
			}
			console.call(console.owner, http.MethodDelete, "/grants/"+grant.ID, nil, http.StatusConflict)
			if _, err := service.SetBinding(ctx, first.Workspace, "", 1); err != nil {
				t.Fatal(err)
			}
			console.call(console.owner, http.MethodDelete, "/grants/"+grant.ID, nil, http.StatusNoContent)
		})
	}
}
