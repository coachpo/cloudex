package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

var ErrGitSnapshot = errors.New("Git snapshot unavailable")

func Git(ctx context.Context, engine runtime.Engine, id string) (*store.Git, error) {
	var out capped
	code, e := engine.Run(ctx, id, runtime.Exec{Args: []string{"workspace-control", "git"}, Dir: runtime.WorkDir, Stdout: &out})
	if e != nil {
		return nil, e
	}
	if code != 0 {
		return nil, ErrGitSnapshot
	}
	// An omitted field is not a clean snapshot; empty status and patch are valid.
	var snapshot struct {
		Head      *string `json:"head"`
		Status    *string `json:"status"`
		Patch     *string `json:"patch"`
		Truncated *bool   `json:"truncated"`
	}
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil || snapshot.Head == nil || strings.TrimSpace(*snapshot.Head) == "" ||
		snapshot.Status == nil || snapshot.Patch == nil || snapshot.Truncated == nil {
		return nil, ErrGitSnapshot
	}
	return &store.Git{Head: *snapshot.Head, Status: *snapshot.Status, Patch: *snapshot.Patch, Truncated: *snapshot.Truncated}, nil
}
