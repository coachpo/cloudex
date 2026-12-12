package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/control"
	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

type gitSnapshotEngine struct {
	inspectedContainer
	exit   int
	output string
	err    error
}

func (e gitSnapshotEngine) Run(_ context.Context, _ string, exec runtime.Exec) (int, error) {
	_, _ = io.WriteString(exec.Stdout, e.output)
	return e.exit, e.err
}

func TestGitSnapshotFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		exit   int
		output string
		err    error
		status int
		code   string
		want   store.Git
	}{
		{name: "nonzero exit", exit: 128, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "malformed output", output: "{", status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "null snapshot", output: "null", status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "missing HEAD", output: `{"status":"","patch":"","truncated":false}`, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "blank HEAD", output: `{"head":" ","status":"","patch":"","truncated":false}`, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "missing status", output: `{"head":"abcd1234","patch":"","truncated":false}`, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "null patch", output: `{"head":"abcd1234","status":"","patch":null,"truncated":false}`, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "missing truncation flag", output: `{"head":"abcd1234","status":"","patch":""}`, status: http.StatusServiceUnavailable, code: "GIT_SNAPSHOT_FAILED"},
		{name: "runtime failed", err: errors.New("execution failed"), status: http.StatusServiceUnavailable, code: "RUNTIME_UNAVAILABLE"},
		{name: "host unreachable", err: runtime.ErrHostUnavailable, status: http.StatusServiceUnavailable, code: "HOST_UNREACHABLE"},
		{name: "runtime deadline takes precedence over exit", exit: -1, err: errors.Join(runtime.ErrHostUnavailable, context.DeadlineExceeded), status: http.StatusServiceUnavailable, code: "RUNTIME_UNAVAILABLE"},
		{name: "container removed", err: runtime.ErrMissing, status: http.StatusNotFound, code: "NOT_FOUND"},
		{name: "clean snapshot", output: `{"head":"abcd1234","status":"","patch":"","truncated":false}`, status: http.StatusOK, want: store.Git{Head: "abcd1234"}},
		{name: "truncated snapshot", output: `{"head":"abcd1234","status":" M foo","patch":"+new content","truncated":true}`, status: http.StatusOK, want: store.Git{Head: "abcd1234", Status: " M foo", Patch: "+new content", Truncated: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newDB(t)
			w := seedWorkspace(t, db, "running", nil)
			engine := gitSnapshotEngine{
				inspectedContainer: inspectedContainer{container: runtime.Container{ID: "fixture-container", State: "running"}},
				exit:               tc.exit,
				output:             tc.output,
				err:                tc.err,
			}
			a := newTestAPI(t, &control.Control{Store: db, Engine: engine})
			a.login()
			path := "/workspaces/" + w.ID + "/git"
			if tc.code != "" {
				a.expectProblem(http.MethodGet, path, nil, tc.status, tc.code)
				return
			}
			var got store.Git
			a.call(http.MethodGet, path, nil, tc.status, &got)
			if got != tc.want {
				t.Fatalf("Git snapshot = %+v, want %+v", got, tc.want)
			}
		})
	}
}
