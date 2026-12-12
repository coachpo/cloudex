-- +goose Up
ALTER TABLE host_images ADD COLUMN probe_failed INTEGER NOT NULL DEFAULT 0
  CHECK (probe_failed IN (0,1) AND (probe_failed=0 OR ready=0));
