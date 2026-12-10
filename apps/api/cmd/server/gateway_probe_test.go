package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coachpo/cloudex/apps/api/internal/codexgateway"
	"github.com/coachpo/cloudex/apps/api/internal/control"
	"github.com/coachpo/cloudex/apps/api/internal/httpapi"
	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func TestDockerWorkspaceGatewayCheck(t *testing.T) {
	client := dockerGatewayAcceptanceClient(t)
	if client.gatewayHost == "" {
		t.Skip("set CLOUDEX_TEST_DOCKER=1 and CLOUDEX_TEST_GATEWAY_DNS for a disposable Docker daemon")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	db, key := acceptanceStore(t, ctx, t.TempDir())
	tlsServer, origin, trust := makeAcceptanceTLS(t, client.gatewayHost)
	service, err := codexgateway.New(ctx, codexgateway.Config{Store: db, Key: key, Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	instance, err := db.Instance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := runtime.NewDocker(instance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	handler := (&httpapi.Server{Control: &control.Control{Store: db, Engine: engine},
		Origin: origin, GrantGateway: service}).Handler(http.NotFoundHandler())
	var response, redirects atomic.Int32
	tlsServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/g/v1/codex-settings" && response.Load() != 0 {
			w.Header().Set("Location", "/unexpected")
			w.WriteHeader(int(response.Load()))
			return
		}
		if r.URL.Path == "/unexpected" {
			redirects.Add(1)
		}
		handler.ServeHTTP(w, r)
	})
	tlsServer.StartTLS()
	t.Cleanup(tlsServer.Close)

	grant := store.Grant{ID: store.ID(), Channel: "codex", ClientID: "test-client", Issuer: "https://issuer.example.test",
		Subject: "probe-fixture", UpstreamUserID: "fixture-user", UpstreamWorkspaceID: "fixture-workspace",
		Status: store.GrantActive, Credential: []byte("synthetic-ciphertext"), ExpiresAt: time.Now().Add(time.Hour)}
	grant.RegistrationID = store.GrantRegistrationID(grant.Channel, grant.Issuer, grant.ClientID)
	if err := db.AddGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	workspace := store.Workspace{ID: store.ID(), Name: "gateway-probe", Image: client.image,
		Branch: "main", CPU: 500, Memory: 512, Desired: "running"}
	op, err := db.CreateWithGrant(ctx, workspace, "", "", nil, grant.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	spec := runtime.Spec{WorkspaceID: workspace.ID, CreationOperationID: op.ID, Generation: op.Target,
		ProjectVolumeRevision: 1, Image: workspace.Image, CPU: workspace.CPU, Memory: workspace.Memory}
	container, err := engine.Ensure(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := engine.Remove(cleanup, spec); err != nil {
			t.Error(err)
		}
		if err := engine.Purge(cleanup, spec, true); err != nil {
			t.Error(err)
		}
	})

	setup := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/setup", strings.NewReader(`{"username":"admin","password":"synthetic-password"}`))
	setup.Header.Set("Origin", origin)
	setupResponse := httptest.NewRecorder()
	handler.ServeHTTP(setupResponse, setup)
	if setupResponse.Code != http.StatusOK || len(setupResponse.Result().Cookies()) != 1 {
		t.Fatalf("test administrator setup failed: HTTP %d", setupResponse.Code)
	}
	session := setupResponse.Result().Cookies()[0]
	check := func(want runtime.GatewayProbeStatus) {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/workspaces/"+workspace.ID+"/gateway-check", nil)
		req.Header.Set("Origin", origin)
		req.AddCookie(session)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		var result struct {
			Data map[string]runtime.GatewayProbeStatus
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != http.StatusOK || err != nil || len(result.Data) != 1 || result.Data["status"] != want {
			t.Fatalf("gateway check HTTP %d, status %q, want %q (JSON error %v)", w.Code, result.Data["status"], want, err)
		}
	}
	check(runtime.GatewayNotReady)
	if err := engine.Start(ctx, container.ID); err != nil {
		t.Fatal(err)
	}
	info, err := engine.Inspect(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := waitForAcceptanceGatewayBoot(ctx, engine, spec, info); err != nil {
		t.Fatal(err)
	}
	workspace = finishAcceptanceWorkspace(t, ctx, db, op, info)
	if err := service.ReconcileGateway(ctx, workspace, info, engine); err != nil {
		t.Fatal(err)
	}
	check(runtime.GatewayTLSFailed)
	installCA := exec.CommandContext(ctx, "docker", "exec", "-i", "--user", "0:0", info.ID,
		"sh", "-c", "cat >/usr/local/share/ca-certificates/cloudex-probe-fixture.crt && update-ca-certificates")
	installCA.Stdin = bytes.NewReader(trust)
	if out, err := installCA.CombinedOutput(); err != nil {
		t.Fatalf("install fixture CA: %v\n%s", err, out)
	}
	check(runtime.GatewayReachable)
	response.Store(http.StatusTemporaryRedirect)
	check(runtime.GatewayRouteFailed)
	response.Store(http.StatusUnauthorized)
	check(runtime.GatewayAuthFailed)
	if redirects.Load() != 0 {
		t.Fatal("the probe followed a redirect supplied by the gateway")
	}
}
