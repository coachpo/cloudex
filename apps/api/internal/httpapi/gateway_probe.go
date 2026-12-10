package httpapi

import (
	"net/http"

	"github.com/coachpo/cloudex/apps/api/internal/runtime"
)

func (s *Server) probeWorkspaceGateway(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := shortCall(r)
	defer cancel()
	id := workspaceID(r)
	binding, err := s.GrantGateway.Binding(ctx, id)
	if err != nil {
		grantFailure(w, r, err)
		return
	}
	status := runtime.GatewayNotReady
	if binding.Readiness == "ready" {
		status, err = s.Control.ProbeGateway(ctx, id, binding.BindingRevision)
		if err != nil {
			failure(w, r, err)
			return
		}
	}
	reply(w, r, http.StatusOK, map[string]runtime.GatewayProbeStatus{"status": status})
}
