package httpapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coachpo/cloudex/apps/api/internal/control"
	"github.com/coachpo/cloudex/apps/api/internal/remote"
	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
	"github.com/coder/websocket"
	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

const testOrigin = "http://localhost:3000"
const syntheticPassword = "test-admin-not-for-deployment"

type testAPI struct {
	t      *testing.T
	server *httptest.Server
	client *http.Client
}

func newTestAPI(t *testing.T, c *control.Control) testAPI {
	t.Helper()
	if e := c.Store.CreateAdmin(t.Context(), "admin", syntheticPassword, digest("test-admin-session"), time.Now().Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	return newUninitializedTestAPI(t, c)
}

func newUninitializedTestAPI(t *testing.T, c *control.Control) testAPI {
	t.Helper()
	block, e := aes.NewCipher(make([]byte, 32))
	if e != nil {
		t.Fatal(e)
	}
	if c.Key, e = cipher.NewGCM(block); e != nil {
		t.Fatal(e)
	}
	return newTestServer(t, &Server{Control: c, Origin: testOrigin})
}

func newTestServer(t *testing.T, server *Server) testAPI {
	t.Helper()
	srv := httptest.NewServer(server.Handler(http.NotFoundHandler()))
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return testAPI{t, srv, &http.Client{Jar: jar, Timeout: 25 * time.Second}}
}

func (a testAPI) raw(method, path, origin, key string, body any) *http.Response {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			a.t.Fatal(e)
		}
		reader = strings.NewReader(string(b))
	}
	r, e := http.NewRequest(method, a.server.URL+"/api/v1"+path, reader)
	if e != nil {
		a.t.Fatal(e)
	}
	r.Header.Set("Origin", origin)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	res, e := a.client.Do(r)
	if e != nil {
		a.t.Fatal(e)
	}
	return res
}

func (a testAPI) call(method, path string, body any, want int, dest any) {
	a.t.Helper()
	res := a.raw(method, path, testOrigin, "", body)
	defer res.Body.Close()
	raw, e := io.ReadAll(res.Body)
	if e != nil {
		a.t.Fatal(e)
	}
	if res.StatusCode != want {
		a.t.Fatalf("%s %s: %d, expected %d: %s", method, path, res.StatusCode, want, raw)
	}
	if dest != nil {
		var data struct{ Data json.RawMessage }
		if e = json.Unmarshal(raw, &data); e != nil {
			a.t.Fatal(e)
		}
		if e = json.Unmarshal(data.Data, dest); e != nil {
			a.t.Fatalf("decode %s: %v: %s", path, e, raw)
		}
	}
}

func newDB(t *testing.T) *store.Store {
	t.Helper()
	s, e := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func (a testAPI) login() {
	a.t.Helper()
	a.call("POST", "/auth/login", map[string]string{"username": "admin", "password": syntheticPassword}, 200, nil)
}

func TestAdminSetupAndAccount(t *testing.T) {
	a := newUninitializedTestAPI(t, &control.Control{Store: newDB(t)})
	var setup struct{ Required bool }
	var session struct{ Username string }
	assertProblem := func(method, path string, body any, status int, code string) {
		t.Helper()
		res := a.raw(method, path, testOrigin, "", body)
		defer res.Body.Close()
		var payload struct{ Error struct{ Code string } }
		if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status || payload.Error.Code != code {
			t.Fatalf("%s %s: got %d %s, want %d %s", method, path, res.StatusCode, payload.Error.Code, status, code)
		}
	}
	credentials := map[string]string{"username": "admin", "password": syntheticPassword}
	a.call("GET", "/auth/setup", nil, 200, &setup)
	if !setup.Required {
		t.Fatal("empty database does not require setup")
	}
	assertProblem("POST", "/auth/login", credentials, 409, "SETUP_REQUIRED")
	assertProblem("POST", "/auth/setup", map[string]string{"username": " admin", "password": syntheticPassword}, 400, "INVALID_USERNAME")
	assertProblem("POST", "/auth/setup", map[string]string{"username": "admin", "password": strings.Repeat("密", 25)}, 400, "INVALID_PASSWORD_LENGTH")
	foreign := a.raw("POST", "/auth/setup", "https://unrelated.example", "", credentials)
	foreign.Body.Close()
	if foreign.StatusCode != 403 {
		t.Fatalf("foreign origin setup: got HTTP %d", foreign.StatusCode)
	}
	a.call("POST", "/auth/setup", credentials, 200, &session)
	if session.Username != "admin" {
		t.Fatalf("setup returned username %q", session.Username)
	}
	session.Username = ""
	a.call("GET", "/auth/session", nil, 200, &session)
	if session.Username != "admin" {
		t.Fatalf("setup session has username %q", session.Username)
	}
	a.call("GET", "/auth/setup", nil, 200, &setup)
	if setup.Required {
		t.Fatal("setup is still required")
	}
	assertProblem("POST", "/auth/setup", credentials, 409, "SETUP_COMPLETED")

	other := a
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other.client = &http.Client{Jar: jar, Timeout: a.client.Timeout}
	other.login()
	serverURL, err := url.Parse(a.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	originalCookies := a.client.Jar.Cookies(serverURL)
	const newPassword = "updated-synthetic-password"
	change := map[string]string{"username": "operator", "current_password": "wrong-password", "new_password": newPassword}
	assertProblem("PUT", "/auth/account", change, 403, "INVALID_PASSWORD")
	a.call("GET", "/auth/session", nil, 200, nil)
	other.call("GET", "/auth/session", nil, 200, nil)
	change["current_password"] = syntheticPassword
	a.call("PUT", "/auth/account", change, 200, &session)
	if session.Username != "operator" {
		t.Fatalf("account update returned username %q", session.Username)
	}
	session.Username = ""
	a.call("GET", "/auth/session", nil, 200, &session)
	if session.Username != "operator" {
		t.Fatalf("replacement session has username %q", session.Username)
	}
	other.call("GET", "/auth/session", nil, 401, nil)
	jar.SetCookies(serverURL, originalCookies)
	other.call("GET", "/auth/session", nil, 401, nil)
	a.call("POST", "/auth/login", credentials, 401, nil)
	a.call("POST", "/auth/login", map[string]string{"username": "operator", "password": syntheticPassword}, 401, nil)
	other.call("POST", "/auth/login", map[string]string{"username": "operator", "password": newPassword}, 200, nil)

	a.call("PUT", "/auth/account", map[string]string{"username": "renamed", "current_password": newPassword}, 200, nil)
	other.call("GET", "/auth/session", nil, 401, nil)
	other.call("POST", "/auth/login", map[string]string{"username": "renamed", "password": newPassword}, 200, nil)
}

func TestSessionAndOriginBoundaries(t *testing.T) {
	s := newDB(t)
	a := newTestAPI(t, &control.Control{Store: s})
	a.call("GET", "/workspaces", nil, 401, nil)
	req := a.raw("POST", "/auth/login", "https://unrelated.example", "", map[string]string{"username": "admin", "password": syntheticPassword})
	req.Body.Close()
	if req.StatusCode != 403 {
		t.Fatalf("foreign origin accepted: %d", req.StatusCode)
	}
	a.login()
	res := a.raw("GET", "/workspaces/placeholder/terminal", "https://unrelated.example", "", nil)
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("foreign terminal origin accepted: %d", res.StatusCode)
	}
	a.call("POST", "/auth/logout", nil, 200, nil)
	a.call("GET", "/workspaces", nil, 401, nil)
}

func TestRepositoryCredentialsAreWriteOnly(t *testing.T) {
	ctx := t.Context()
	s := newDB(t)
	a := newTestAPI(t, &control.Control{Store: s})
	const firstToken = "synthetic-initial-credential"
	const secondToken = "synthetic-replacement-credential"
	const host = "git.example.test:8443"
	assertResponse := func(res *http.Response, status int, dest any) {
		t.Helper()
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("unexpected credential response status: %d, %v", res.StatusCode, err)
		}
		for _, token := range []string{firstToken, secondToken} {
			if strings.Contains(string(raw), token) {
				t.Fatal("credential token appeared in a response")
			}
		}
		if dest != nil {
			var envelope struct{ Data json.RawMessage }
			if err := json.Unmarshal(raw, &envelope); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(envelope.Data, dest); err != nil {
				t.Fatal(err)
			}
		}
	}
	a.login()
	create := func(token string) acceptance {
		var got acceptance
		assertResponse(a.raw("POST", "/workspaces", testOrigin, "my-private-workspace", map[string]any{
			"name":       "private",
			"repository": map[string]any{"url": "https://" + host + "/example/repo", "credential": repositoryCredentialInput{Username: "git", Token: token}},
		}), 202, &got)
		return got
	}
	created := create(firstToken)
	if replay := create(secondToken); replay != created {
		t.Fatal("a retry with the same idempotency key and a different token did not return the original operation")
	}
	if saved, err := s.RepositoryCredential(ctx, created.Workspace); err != nil || saved.Host != host || saved.Token != firstToken {
		t.Fatalf("Create or its idempotent replay did not preserve the original host and token: %v", err)
	}
	op, err := s.Operation(ctx, created.Op)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishOp(ctx, op, "running", &store.Container{Generation: 1, ID: "container", Status: "running"}, ""); err != nil {
		t.Fatal(err)
	}
	workspace := "/workspaces/" + created.Workspace
	path := workspace + "/repository-credential"
	assertStatus := func(res *http.Response, configured bool, username string) {
		t.Helper()
		var status map[string]any
		assertResponse(res, 200, &status)
		if len(status) != 2 || status["configured"] != configured || status["username"] != username {
			t.Fatal("unexpected credential status shape or value")
		}
	}
	assertStatus(a.raw("GET", path, "", "", nil), true, "git")
	assertStatus(a.raw("PUT", path, testOrigin, "", repositoryCredentialInput{Username: "updated", Token: secondToken}), true, "updated")
	if saved, err := s.RepositoryCredential(ctx, created.Workspace); err != nil || saved.Host != host || saved.Username != "updated" || saved.Token != secondToken {
		t.Fatalf("PUT did not persist the replacement credential for the repository host: %v", err)
	}
	assertStatus(a.raw("GET", path, "", "", nil), true, "updated")
	assertResponse(a.raw("GET", workspace, "", "", nil), 200, nil)
	assertResponse(a.raw("GET", "/workspaces", "", "", nil), 200, nil)
	assertResponse(a.raw("DELETE", path, testOrigin, "", nil), 204, nil)
	assertStatus(a.raw("GET", path, "", "", nil), false, "")
	if _, err := s.RepositoryCredential(ctx, created.Workspace); !errors.Is(err, store.ErrMissing) {
		t.Fatalf("credential row remains after removal: %v", err)
	}
}

type acceptance struct {
	Workspace string `json:"workspace_id"`
	Op        string `json:"operation_id"`
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	until := time.Now().Add(20 * time.Second)
	for time.Now().Before(until) {
		if condition() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
func (a testAPI) opDone(id string) {
	a.t.Helper()
	waitFor(a.t, "operation "+id, func() bool {
		var o store.Operation
		a.call("GET", "/operations/"+id, nil, 200, &o)
		if o.Status == "failed" {
			a.t.Fatalf("%s failed: %s", o.Type, o.Error)
		}
		return o.Status == "succeeded"
	})
}
func (a testAPI) openTerminal(ctx context.Context, path string) *websocket.Conn {
	a.t.Helper()
	u, _ := url.Parse(a.server.URL)
	h := http.Header{"Origin": {testOrigin}}
	for _, ck := range a.client.Jar.Cookies(u) {
		h.Add("Cookie", ck.String())
	}
	conn, res, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(a.server.URL, "http")+"/api/v1"+path+"/terminal", &websocket.DialOptions{HTTPHeader: h})
	if e != nil {
		a.t.Fatalf("terminal dial: %v (%v)", e, res)
	}
	return conn
}

func (a testAPI) shell(path string, cols, rows int, command, marker string) string {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(a.t.Context(), 10*time.Second)
	defer cancel()
	conn := a.openTerminal(ctx, path)
	defer conn.CloseNow()
	resize, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
	for _, m := range []struct {
		kind websocket.MessageType
		data []byte
	}{
		{websocket.MessageText, resize}, {websocket.MessageBinary, []byte(command + "\r")},
	} {
		if e := conn.Write(ctx, m.kind, m.data); e != nil {
			a.t.Fatal(e)
		}
	}
	var out strings.Builder
	for !strings.Contains(out.String(), marker) {
		_, b, e := conn.Read(ctx)
		if e != nil {
			a.t.Fatalf("terminal did not print %q: %v (got %q)", marker, e, out.String())
		}
		out.Write(b)
	}
	return out.String()
}

func TestDockerWorkspaceLifecycle(t *testing.T) {
	if os.Getenv("CLOUDEX_TEST_DOCKER") != "1" {
		t.Skipf("set CLOUDEX_TEST_DOCKER=1 on a disposable Docker daemon with %s available", store.DefaultWorkspaceImage)
	}
	ctx := t.Context()
	s := newDB(t)
	if image := os.Getenv("CLOUDEX_TEST_WORKSPACE_IMAGE"); image != "" {
		if err := s.SetWorkspaceImage(ctx, image); err != nil {
			t.Fatal(err)
		}
	}
	instance, e := s.Instance(ctx)
	if e != nil {
		t.Fatal(e)
	}
	d, e := runtime.NewDocker(instance)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { d.Close() })
	docker, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { docker.Close() })
	networkName := "cloudex-lifecycle-" + instance[:12]
	bridge, err := docker.NetworkCreate(ctx, networkName, client.NetworkCreateOptions{Driver: "bridge"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := docker.NetworkRemove(cleanup, bridge.ID, client.NetworkRemoveOptions{}); err != nil {
			t.Error(err)
		}
	})
	c := &control.Control{Store: s, Engine: d, SSH: remote.Config{Network: networkName}}
	a := newTestAPI(t, c)
	a.login()
	run := func() func() {
		workerCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- c.Run(workerCtx) }()
		return func() {
			stop()
			if e := <-done; e != nil {
				t.Error(e)
			}
		}
	}
	stop := run()
	t.Cleanup(func() {
		if stop != nil {
			stop()
		}
	})
	create := func(name string) (string, string, runtime.Container) {
		t.Helper()
		var created acceptance
		a.call("POST", "/workspaces", map[string]any{"name": name, "resources": map[string]int{"cpu_milli": 500, "memory_mb": 512}}, 202, &created)
		path := "/workspaces/" + created.Workspace
		t.Cleanup(func() {
			end, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			for _, g := range []int{1, 2, 3, 4} {
				if e := d.Remove(end, runtime.Spec{WorkspaceID: created.Workspace, Generation: g}); e != nil {
					t.Error(e)
				}
			}
			// This scenario can exit either side of its single Reset.
			for revision := 0; revision <= 1; revision++ {
				if e := d.Purge(end, runtime.Spec{WorkspaceID: created.Workspace, ProjectVolumeRevision: revision}, true); e != nil {
					t.Error(e)
				}
			}
		})
		a.opDone(created.Op)
		var info runtime.Container
		a.call("GET", path+"/inspect", nil, 200, &info)
		return created.Workspace, path, info
	}
	imageWorkspace, imagePath, imageInfo := create("image home")
	if !a.exec(d, imageInfo.ID, `test -w ~/.config && test -s ~/.bashrc`) {
		t.Fatal("the fresh container did not inherit the image's home files")
	}
	if !a.exec(d, imageInfo.ID, `set -eu
cd /workspace
git init --quiet --initial-branch=main fixture-repository
git -C fixture-repository -c user.name=Fixture -c user.email=fixture@example.test -c commit.gpgsign=false \
    commit --quiet --allow-empty -m Fixture
git -C fixture-repository tag release-only
mv project fixture-original-project
if workspace-control init /workspace/fixture-repository release-only; then exit 1; fi
test ! -e project
workspace-control init /workspace/fixture-repository main
test "$(git -C project symbolic-ref --short HEAD)" = main`) {
		t.Fatal("workspace initialization did not reject a tag-only reference and retry with a branch")
	}
	var op acceptance
	a.call("DELETE", imagePath, map[string]any{"confirm": imageWorkspace, "purge": true}, 202, &op)
	a.opDone(op.Op)

	workspace, path, info := create("acceptance")
	old := info.ID
	if info.State != "running" || old == "" {
		t.Fatalf("inspect: %+v", info)
	}
	a.call("GET", path+"/metrics", nil, 200, nil)
	a.call("GET", "/hosts/local/containers", nil, 200, nil)
	var projectVolume, sshVolume string
	for _, mount := range info.Mounts {
		switch mount.Destination {
		case "/workspace":
			projectVolume = mount.Name
		case "/var/lib/cloudex-ssh":
			sshVolume = mount.Name
		}
	}
	if projectVolume == "" || sshVolume == "" {
		t.Fatal("Docker did not report the project and SSH host identity volumes")
	}
	out := a.shell(path, 113, 37, `printf '%s' "$$" > terminal.pid; printf "kept\n" > keep.txt; printf "login-fixture" > ~/.lifecycle-fixture; stty size; printf 'TERM%s\n' '_DONE'`, "TERM_DONE")
	if !strings.Contains(out, "37 113") {
		t.Fatalf("PTY size missing: %q", out)
	}
	waitFor(t, "terminal process to exit after disconnect", func() bool {
		return a.exec(d, info.ID, `test -s terminal.pid && ! kill -0 "$(cat terminal.pid)" 2>/dev/null`)
	})
	if !a.exec(d, info.ID, `set -eu
mkdir -p ~/.local/bin
printf 'user tool' > ~/.local/bin/fixture-tool`) {
		t.Fatal("could not prepare local files in the container home")
	}
	checkLocalHome := `set -eu
grep -Fxq 'user tool' ~/.local/bin/fixture-tool
grep -Fxq 'login-fixture' ~/.lifecycle-fixture`
	checkFreshHome := `set -eu
test -s ~/.bashrc
test ! -e ~/.local/bin/fixture-tool
test ! -e ~/.lifecycle-fixture`
	var activate acceptance
	a.call("POST", path+"/stop", nil, 202, &activate)
	a.opDone(activate.Op)
	a.call("POST", path+"/start", nil, 202, &activate)
	a.opDone(activate.Op)
	a.call("GET", path+"/inspect", nil, 200, &info)
	if info.ID != old || !a.exec(d, info.ID, checkLocalHome) {
		t.Fatal("Stop and Start should preserve the original container and its home files")
	}

	if err := s.SetRepositoryCredential(ctx, workspace, &store.RepositoryCredential{
		Host: "git.example.test", Username: "fixture-user", Token: "synthetic-docker-git-token",
	}); err != nil {
		t.Fatal(err)
	}
	if !a.exec(d, info.ID, `test ! -e /etc/cloudex/git-credential.json`) {
		t.Fatal("saving the repository credential changed the existing container")
	}

	if _, err := docker.ContainerKill(ctx, old, client.ContainerKillOptions{Signal: "SIGKILL"}); err != nil {
		t.Fatal(err)
	}
	if _, err := docker.ContainerRemove(ctx, old, client.ContainerRemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	a.call("POST", path+"/rebuild", nil, 202, &activate)
	a.opDone(activate.Op)
	a.call("GET", path+"/inspect", nil, 200, &info)
	if info.ID == old || !a.exec(d, info.ID, checkFreshHome+`
test "$(cat keep.txt)" = kept`) {
		t.Fatal("Rebuild after container loss did not initialize a fresh home and keep the project")
	}
	var keptSSHVolume, hasHomeVolume bool
	for _, mount := range info.Mounts {
		hasHomeVolume = hasHomeVolume || mount.Destination == "/home/coder"
		keptSSHVolume = keptSSHVolume || (mount.Destination == "/var/lib/cloudex-ssh" && mount.Name == sshVolume)
	}
	if hasHomeVolume || !keptSSHVolume {
		t.Fatal("Rebuild did not retain the SSH host identity volume and omit the home mount")
	}
	if !a.exec(d, info.ID, `export GIT_TERMINAL_PROMPT=0
test "$(stat -c '%u:%g:%a' /etc/cloudex/git-credential.json)" = 10001:10001:600 || exit 1
matching=$(printf 'protocol=https\nhost=git.example.test\n\n' | git credential fill) || exit 1
printf '%s\n' "$matching" | grep -Fxq 'username=fixture-user' &&
printf '%s\n' "$matching" | grep -Fxq 'password=synthetic-docker-git-token' || exit 1
if unmatched=$(printf 'protocol=https\nhost=other.example.test\n\n' | git credential fill 2>/dev/null); then exit 1; fi
test -z "$unmatched"`) {
		t.Fatal("Git credential helper did not serve only the configured repository host")
	}
	if !a.exec(d, info.ID, `printf 'before\n' > tracked.txt && git add tracked.txt &&
git -c user.name=Fixture -c user.email=fixture@example.test -c commit.gpgsign=false commit -qm tracked &&
printf 'after\n' > tracked.txt`) {
		t.Fatal("could not set up tracked changes for the Git snapshot")
	}
	var snapshot store.Git
	a.call("GET", path+"/git", nil, 200, &snapshot)
	if snapshot.Head == "" || !strings.Contains(snapshot.Status, "?? keep.txt") ||
		!strings.Contains(snapshot.Patch, "+after") || strings.Contains(snapshot.Patch, "keep.txt") {
		t.Fatalf("Git snapshot did not distinguish tracked and untracked changes: %+v", snapshot)
	}

	old = info.ID

	if _, err := docker.ContainerPause(ctx, info.ID, client.ContainerPauseOptions{}); err != nil {
		t.Fatal(err)
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, err = d.Run(probe, info.ID, runtime.Exec{Args: []string{"workspace-control", "git"}, Dir: runtime.WorkDir})
	cancel()
	if !errors.Is(err, runtime.ErrExecPaused) {
		t.Fatalf("Docker did not report a confirmed pause before Exec creation: %v", err)
	}
	waitFor(t, "paused workspace status", func() bool {
		var w store.Workspace
		a.call("GET", path, nil, 200, &w)
		return w.Paused && w.Observed == "stopped"
	})
	a.call("POST", path+"/start", nil, 409, nil)
	a.call("POST", path+"/stop", nil, 202, &op)
	a.opDone(op.Op)
	a.call("GET", path+"/inspect", nil, 200, &info)
	if info.State != "exited" {
		t.Fatalf("Stop finished without terminating the paused container: %s", info.State)
	}
	a.call("POST", path+"/start", nil, 202, &op)
	a.opDone(op.Op)

	if !a.exec(d, info.ID, `printf 'reset sentinel' > ~/.lifecycle-fixture`) {
		t.Fatal("could not prepare home state before Reset")
	}
	a.call("DELETE", path+"/repository-credential", nil, 204, nil)
	if !a.exec(d, info.ID, `test -f /etc/cloudex/git-credential.json`) {
		t.Fatal("clearing the repository credential changed the existing container")
	}

	old = info.ID
	a.call("POST", path+"/reset", nil, 400, nil)
	a.call("POST", path+"/reset", map[string]string{"confirm": workspace}, 202, &op)
	a.opDone(op.Op)
	a.call("GET", path+"/inspect", nil, 200, &info)
	if info.ID == old || !a.exec(d, info.ID, checkFreshHome+"\ntest ! -e keep.txt && test ! -e /etc/cloudex/git-credential.json") {
		t.Fatal("Reset did not initialize a fresh home, recreate the project, or omit the cleared credential")
	}
	for _, mount := range info.Mounts {
		if mount.Destination == "/workspace" {
			projectVolume = mount.Name
		}
	}
	a.call("DELETE", path, map[string]any{"confirm": workspace, "purge": true}, 202, &op)
	a.opDone(op.Op)
	a.call("GET", path, nil, 404, nil)
	for _, volume := range []string{projectVolume, sshVolume} {
		if _, err := docker.VolumeInspect(ctx, volume, client.VolumeInspectOptions{}); !errdefs.IsNotFound(err) {
			t.Fatalf("Purge did not remove volume %q: %v", volume, err)
		}
	}

	settings, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fixtureImage := "cloudex/workspace-replacement-test:" + instance[:12]
	if _, err := docker.ImageTag(ctx, client.ImageTagOptions{Source: settings.WorkspaceImage, Target: fixtureImage}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := docker.ImageRemove(cleanup, fixtureImage, client.ImageRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
			t.Error(err)
		}
	})
	if err := s.SetWorkspaceImage(ctx, fixtureImage); err != nil {
		t.Fatal(err)
	}
	frozenID, frozenPath, original := create("replacement preflight")
	if err := s.SetWorkspaceImage(ctx, settings.WorkspaceImage); err != nil {
		t.Fatal(err)
	}
	if !a.exec(d, original.ID, `printf 'keep' > project-fixture && printf 'keep' > ~/.home-fixture`) {
		t.Fatal("could not prepare existing Workspace files")
	}
	if _, err := docker.ImageRemove(ctx, fixtureImage, client.ImageRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	missingImageResult := func(kind string, op acceptance) {
		t.Helper()
		var result store.Operation
		waitFor(t, kind+" result with missing image", func() bool {
			a.call("GET", "/operations/"+op.Op, nil, 200, &result)
			return result.Status == "failed" || result.Status == "succeeded"
		})
		if result.Status != "failed" || !strings.Contains(result.Error, fixtureImage) {
			t.Fatalf("%s did not report the missing recorded image: %+v", kind, result)
		}
		var current runtime.Container
		a.call("GET", frozenPath+"/inspect", nil, 200, &current)
		if current.ID != original.ID || current.State != "running" || !a.exec(d, original.ID, `test "$(cat project-fixture)" = keep && test "$(cat ~/.home-fixture)" = keep`) {
			t.Fatalf("%s with a missing image changed the current container or its files", kind)
		}
	}
	for _, kind := range []string{"rebuild", "reset"} {
		a.call("POST", frozenPath+"/"+kind, map[string]string{"confirm": frozenID}, 202, &op)
		missingImageResult(kind, op)
	}
	for _, kind := range []string{"rebuild", "reset"} {
		stop()
		stop = nil
		a.call("POST", frozenPath+"/"+kind, map[string]string{"confirm": frozenID}, 202, &op)
		claimed, _, err := s.ClaimOp(ctx)
		if err != nil || claimed.ID != op.Op {
			t.Fatalf("claim %s before worker restart: %+v, %v", kind, claimed, err)
		}
		// Resume from the durable mark of a worker that exited before its first Docker mutation.
		if err := s.BeginReplacement(ctx, claimed); err != nil {
			t.Fatal(err)
		}
		stop = run()
		missingImageResult(kind+" replay", op)
		a.shell(frozenPath, 80, 24, `test "$(cat project-fixture)" = keep && printf 'REPLAY%s\n' '_READY'`, "REPLAY_READY")
	}
}

func TestDockerHostRemovalPreservesVolumes(t *testing.T) {
	if os.Getenv("CLOUDEX_TEST_DOCKER") != "1" {
		t.Skipf("set CLOUDEX_TEST_DOCKER=1 on a disposable Docker daemon with %s available", store.DefaultWorkspaceImage)
	}
	docker, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { docker.Close() })
	for _, fixture := range []struct {
		name         string
		purge        bool
		disk         int64
		cleanupLater bool
		cancel       bool
	}{
		{name: "purged", purge: true, disk: 1024},
		{name: "retained", disk: 1024},
		{name: "retained with zero reservation"},
		{name: "retained then purged", disk: 1024, cleanupLater: true},
		{name: "retained after cancelling offline cleanup", disk: 1024, cancel: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			ctx, db := t.Context(), newDB(t)
			instance, err := db.Instance(ctx)
			if err != nil {
				t.Fatal(err)
			}
			host, _, serial := addDeletionAgent(t, db, "online")
			engine, err := runtime.NewRemoteDocker(instance, host, func(ctx context.Context, _, _ string) (net.Conn, error) {
				return docker.Dialer()(ctx)
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { engine.Close() })
			w := store.Workspace{ID: store.ID(), Name: "Host removal fixture", HostID: host, Image: store.DefaultWorkspaceImage,
				Branch: "main", CPU: 500, Memory: 512, Disk: fixture.disk, Desired: "stopped"}
			create, err := db.Create(ctx, w, "", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			w.Generation = create.Target
			spec := control.WorkspaceSpec(w)
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := engine.Remove(cleanup, spec); err != nil {
					t.Error(err)
				}
				if err := engine.Purge(cleanup, spec, true); err != nil {
					t.Error(err)
				}
			})
			container, err := engine.Ensure(ctx, spec)
			if err != nil || len(container.Mounts) != 2 {
				t.Fatalf("prepare container with project and SSH volumes: %v, %+v", err, container.Mounts)
			}
			if err := db.FinishOp(ctx, create, "stopped", &store.Container{
				ID: container.ID, Generation: w.Generation, ImageID: container.ImageID, Status: container.State,
			}, ""); err != nil {
				t.Fatal(err)
			}
			c := &control.Control{Store: db, Engine: engine}
			workerCtx, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- c.Run(workerCtx) }()
			t.Cleanup(func() {
				stop()
				if err := <-done; err != nil {
					t.Error(err)
				}
			})
			a := newTestAPI(t, c)
			a.login()
			var deletion acceptance
			a.call("DELETE", "/workspaces/"+w.ID, map[string]any{"confirm": w.ID, "purge": fixture.purge}, 202, &deletion)
			a.opDone(deletion.Op)
			if fixture.cleanupLater {
				path := "/hosts/" + host + "/retained-volumes"
				var retained []store.RetainedVolumes
				a.call("GET", path, nil, 200, &retained)
				if len(retained) != 1 || retained[0].WorkspaceID != w.ID || retained[0].ReservedDiskBytes != fixture.disk {
					t.Fatalf("retained volumes after Workspace deletion: %+v", retained)
				}
				for _, mount := range container.Mounts {
					if _, err := docker.VolumeInspect(ctx, mount.Name, client.VolumeInspectOptions{}); err != nil {
						t.Fatalf("Delete did not retain %s: %v", mount.Destination, err)
					}
					if mount.Destination == "/workspace" {
						if _, err := docker.VolumeRemove(ctx, mount.Name, client.VolumeRemoveOptions{}); err != nil {
							t.Fatalf("remove the test project volume out of band: %v", err)
						}
					}
				}
				var cleanup acceptance
				a.call("POST", path+"/"+w.ID+"/purge", map[string]any{"confirm": w.ID}, 202, &cleanup)
				a.opDone(cleanup.Op)
				a.call("GET", path, nil, 200, &retained)
				capacity, err := db.Host(ctx, host)
				if err != nil || len(retained) != 0 || capacity.Reserved.Disk != 0 {
					t.Fatalf("cleanup did not settle resource accounting: %+v %+v %v", retained, capacity.Reserved, err)
				}
			}
			if fixture.cancel {
				if err := db.ExpireHostLease(ctx, host); err != nil {
					t.Fatal(err)
				}
				hostPath := "/hosts/" + host
				path := hostPath + "/retained-volumes"
				var cleanup acceptance
				a.call("POST", path+"/"+w.ID+"/purge", map[string]any{"confirm": w.ID}, 202, &cleanup)
				a.expectProblem("DELETE", hostPath, nil, 409, "HOST_HAS_PENDING_OPERATIONS")
				var retained []store.RetainedVolumes
				a.call("GET", path, nil, 200, &retained)
				if len(retained) != 1 || !retained[0].CleanupCanCancel || retained[0].CleanupOperationID != cleanup.Op {
					t.Fatalf("offline purge should be cancellable: %+v", retained)
				}
				var cancelled store.Operation
				a.call("POST", "/operations/"+cleanup.Op+"/cancel", nil, 200, &cancelled)
				if cancelled.Status != "cancelled" || cancelled.Attempts != 0 {
					t.Fatalf("cancelled cleanup was dispatched: %+v", cancelled)
				}
				if err := db.Heartbeat(ctx, host, serial, store.HostReport{Healthy: true, MaxOperations: 2, CPU: 4000, Memory: 8 << 30}); err != nil {
					t.Fatal(err)
				}
				a.call("GET", path, nil, 200, &retained)
				capacity, err := db.Host(ctx, host)
				if err != nil || capacity.Status != "online" || capacity.Reserved.Disk != fixture.disk || len(retained) != 1 ||
					retained[0].CleanupStatus != "cancelled" || retained[0].CleanupCanCancel || retained[0].ReservedDiskBytes != fixture.disk {
					t.Fatalf("resuming the Host lost the cancelled cleanup or reservation: %+v %+v %v", retained, capacity, err)
				}
				for _, mount := range container.Mounts {
					if _, err := docker.VolumeInspect(ctx, mount.Name, client.VolumeInspectOptions{}); err != nil {
						t.Fatalf("resuming the Host lost %s after cancellation: %v", mount.Destination, err)
					}
				}
			}
			a.call("DELETE", "/hosts/"+host, nil, 204, nil)
			a.call("GET", "/operations/"+deletion.Op, nil, 404, nil)
			if _, err := db.WorkspaceReservation(ctx, w.ID); !errors.Is(err, store.ErrMissing) {
				t.Fatalf("reservation after Host deletion: %v", err)
			}
			for _, mount := range container.Mounts {
				_, err := docker.VolumeInspect(ctx, mount.Name, client.VolumeInspectOptions{})
				removed := fixture.purge || fixture.cleanupLater
				if (removed && !errdefs.IsNotFound(err)) || (!removed && err != nil) {
					t.Fatalf("volume %s after Host removal (removed=%t): %v", mount.Destination, removed, err)
				}
			}
		})
	}
}

func (a testAPI) exec(engine *runtime.Docker, id, command string) bool {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(a.t.Context(), 5*time.Second)
	defer cancel()
	code, e := engine.Run(ctx, id, runtime.Exec{Args: []string{"sh", "-c", command}, Dir: runtime.WorkDir})
	return e == nil && code == 0
}

func (a testAPI) expectProblem(method, path string, body any, status int, code string) {
	a.t.Helper()
	res := a.raw(method, path, testOrigin, "", body)
	defer res.Body.Close()
	var response struct {
		Error struct{ Code, Message string }
	}
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		a.t.Fatalf("%s %s: decode error response: %v", method, path, err)
	}
	if res.StatusCode != status || response.Error.Code != code || response.Error.Message == "" {
		a.t.Fatalf("%s %s: status=%d error=%+v, expected status=%d code=%s", method, path, res.StatusCode, response.Error, status, code)
	}
}
