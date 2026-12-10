package store

import (
	"context"
	"database/sql"
	"errors"
)

const PurgeRetainedVolumes = "purge-retained-volumes"

type RetainedVolumes struct {
	WorkspaceID        string `json:"workspace_id"`
	WorkspaceName      string `json:"workspace_name"`
	DeletedAt          string `json:"deleted_at"`
	ReservedDiskBytes  int64  `json:"reserved_disk_bytes"`
	CleanupOperationID string `json:"cleanup_operation_id,omitempty"`
	CleanupStatus      string `json:"cleanup_status,omitempty"`
	CleanupCanCancel   bool   `json:"cleanup_can_cancel"`
	CleanupError       string `json:"cleanup_error,omitempty"`
}

// The delete receipt records the retention decision even when the disk
// reservation is zero. Keep it visible until the owning Host confirms purge.
const retainedVolumesWhere = `w.assigned_host_id=?1 AND w.deleted_at IS NOT NULL
 AND EXISTS(SELECT 1 FROM operations d WHERE d.workspace_id=w.id AND d.type='delete' AND d.status='succeeded' AND d.purge=0)
 AND NOT EXISTS(SELECT 1 FROM operations p WHERE p.workspace_id=w.id AND p.type='purge-retained-volumes' AND p.status='succeeded')`

func (s *Store) HostRetainedVolumes(ctx context.Context, hostID string) ([]RetainedVolumes, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.id,w.name,w.deleted_at,
 CASE WHEN r.status='retained' THEN r.disk_bytes ELSE 0 END,
 coalesce(p.id,''),coalesce(p.status,''),coalesce(p.status='queued' AND p.attempts=0,0),coalesce(p.error,'')
 FROM workspaces w JOIN workspace_reservations r ON r.workspace_id=w.id
 LEFT JOIN operations p ON p.id=(SELECT q.id FROM operations q
  WHERE q.workspace_id=w.id AND q.type='purge-retained-volumes' ORDER BY q.created_at DESC,q.id DESC LIMIT 1)
 WHERE `+retainedVolumesWhere+` ORDER BY w.deleted_at DESC,w.id`, hostID)
	return collect(rows, err, func(row scanner) (v RetainedVolumes, err error) {
		err = row.Scan(&v.WorkspaceID, &v.WorkspaceName, &v.DeletedAt, &v.ReservedDiskBytes, &v.CleanupOperationID, &v.CleanupStatus, &v.CleanupCanCancel, &v.CleanupError)
		return
	})
}

func findRetainedWorkspace(ctx context.Context, q queryer, hostID, workspaceID string) (Workspace, error) {
	return scanWorkspace(q.QueryRowContext(ctx, "SELECT "+workspaceFields+" FROM workspaces w WHERE "+retainedVolumesWhere+" AND w.id=?2", hostID, workspaceID))
}

func (s *Store) EnqueueRetainedVolumePurge(ctx context.Context, hostID, workspaceID, key, hash string) (o Operation, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		o, err = existingOperation(ctx, tx, key, hash)
		if !errors.Is(err, ErrMissing) {
			return err
		}
		w, err := findRetainedWorkspace(ctx, tx, hostID, workspaceID)
		if err != nil {
			return err
		}
		if err := checkIdle(ctx, tx, w.ID); err != nil {
			return err
		}
		o, err = insertOp(ctx, tx, w, PurgeRetainedVolumes, w.Generation, true, key, hash)
		return err
	})
	return
}
