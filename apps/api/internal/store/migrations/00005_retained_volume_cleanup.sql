-- +goose Up
CREATE TABLE operations_with_volume_cleanup (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  type TEXT NOT NULL CHECK (type IN ('create','start','stop','rebuild','delete','reset','purge-retained-volumes')),
  status TEXT NOT NULL CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
  target_generation INTEGER NOT NULL,
  purge INTEGER NOT NULL DEFAULT 0,
  phase INTEGER NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  idempotency_key TEXT,
  request_hash TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  finished_at TEXT,
  host_id TEXT,
  retry_after INTEGER NOT NULL DEFAULT 0,
  reacquired_reservation INTEGER NOT NULL DEFAULT 0 CHECK (reacquired_reservation IN (0,1))
);

INSERT INTO operations_with_volume_cleanup (id,workspace_id,type,status,target_generation,purge,phase,attempts,
 idempotency_key,request_hash,error,created_at,finished_at,host_id,retry_after,reacquired_reservation)
SELECT id,workspace_id,type,status,target_generation,purge,phase,attempts,
 idempotency_key,request_hash,error,created_at,finished_at,host_id,retry_after,reacquired_reservation
FROM operations;
DROP TABLE operations;
ALTER TABLE operations_with_volume_cleanup RENAME TO operations;
CREATE UNIQUE INDEX one_operation ON operations(workspace_id) WHERE status IN ('queued','running');
CREATE UNIQUE INDEX operation_key ON operations(idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX operation_queue ON operations(status,created_at);
CREATE INDEX operations_by_workspace ON operations(workspace_id);
CREATE INDEX operation_host_status ON operations(host_id,status,created_at);
