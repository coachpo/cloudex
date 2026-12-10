package control

import (
	"context"
	"errors"

	"github.com/coachpo/cloudex/apps/api/internal/runtime"
	"github.com/coachpo/cloudex/apps/api/internal/store"
)

// ProbeGateway checks the current binding without provisioning or rotating it.
func (c *Control) ProbeGateway(ctx context.Context, workspaceID string, bindingRevision int64) (runtime.GatewayProbeStatus, error) {
	credential, err := c.Store.WorkspaceCredential(ctx, workspaceID)
	if errors.Is(err, store.ErrMissing) {
		return runtime.GatewayNotReady, nil
	}
	if err != nil {
		return "", err
	}
	if credential.Status != store.CredentialActive || credential.BindingRevision != bindingRevision {
		return runtime.GatewayNotReady, nil
	}
	status := runtime.ProbeGateway(ctx, c.EngineFor(credential.HostID), credential.DockerID)
	// An overlapping lifecycle or binding change can invalidate the result.
	current, err := c.Store.AuthenticateCredential(ctx, credential.Digest)
	if ctx.Err() != nil {
		return runtime.GatewayRuntimeUnavailable, nil
	}
	if errors.Is(err, store.ErrMissing) || errors.Is(err, store.ErrGrantUnavailable) || err == nil && current != credential {
		return runtime.GatewayNotReady, nil
	}
	return status, err
}
