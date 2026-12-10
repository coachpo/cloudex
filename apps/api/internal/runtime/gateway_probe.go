package runtime

import (
	"context"
	_ "embed"
	"errors"
)

//go:embed gateway_probe.py
var gatewayProbeScript string

type GatewayProbeStatus string

const (
	GatewayReachable          GatewayProbeStatus = "reachable"
	GatewayNotReady           GatewayProbeStatus = "not_ready"
	GatewayHostUnavailable    GatewayProbeStatus = "host_unavailable"
	GatewayRuntimeUnavailable GatewayProbeStatus = "runtime_unavailable"
	GatewayDNSFailed          GatewayProbeStatus = "dns_failed"
	GatewayTLSFailed          GatewayProbeStatus = "tls_failed"
	GatewayRouteFailed        GatewayProbeStatus = "route_failed"
	GatewayAuthFailed         GatewayProbeStatus = "auth_failed"
	GatewayConnectionFailed   GatewayProbeStatus = "connection_failed"
	GatewayResponseFailed     GatewayProbeStatus = "gateway_error"
)

// ProbeGateway runs from the same user and network as the Codex launcher.
// The installed credential and startup settings stay inside the container.
func ProbeGateway(ctx context.Context, engine Engine, containerID string) GatewayProbeStatus {
	// The resolver can outlive a socket timeout or a closed Docker attach.
	code, err := engine.Run(ctx, containerID, Exec{
		Args: []string{"/usr/bin/timeout", "--kill-after=1s", "6s", "/usr/bin/python3", "-I", "-c", gatewayProbeScript},
		Dir:  "/workspace",
	})
	switch {
	case errors.Is(err, ErrHostUnavailable):
		return GatewayHostUnavailable
	case errors.Is(err, ErrMissing), errors.Is(err, ErrExecPaused), errors.Is(err, ErrExecStartConflict):
		return GatewayNotReady
	case err != nil:
		return GatewayRuntimeUnavailable
	}
	switch code {
	case 0:
		return GatewayReachable
	case 10:
		return GatewayNotReady
	case 11:
		return GatewayDNSFailed
	case 12:
		return GatewayTLSFailed
	case 13:
		return GatewayRouteFailed
	case 14:
		return GatewayAuthFailed
	case 15, 124, 137:
		return GatewayConnectionFailed
	case 16:
		return GatewayResponseFailed
	default:
		return GatewayRuntimeUnavailable
	}
}
