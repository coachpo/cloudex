package httpapi

import (
	"net/http"

	"github.com/coachpo/cloudex/apps/api/internal/store"
)

func (s *Server) retainedVolumesForHost(w http.ResponseWriter, r *http.Request) {
	ctx, host := r.Context(), hostID(r)
	if _, err := s.Store.Host(ctx, host); err != nil {
		failure(w, r, err)
		return
	}
	volumes, err := s.Store.HostRetainedVolumes(ctx, host)
	send(w, r, volumes, err)
}

func (s *Server) purgeRetainedVolumes(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !parse(w, r, &in, false) {
		return
	}
	host, workspace := hostID(r), workspaceID(r)
	if in.Confirm != workspace {
		bad(w, r, "Confirm the Workspace ID before deleting its retained volumes.")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) > 128 {
		bad(w, r, "Idempotency-Key is too long.")
		return
	}
	o, err := s.Store.EnqueueRetainedVolumePurge(r.Context(), host, workspace, key, fingerprint([]string{store.PurgeRetainedVolumes, host, workspace}))
	if err != nil {
		failure(w, r, err)
		return
	}
	accepted(w, r, o)
}
