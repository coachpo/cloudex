package store

import (
	"context"

	"github.com/google/uuid"
)

// DefaultWorkspaceImage can be set at build time with -ldflags -X.
var DefaultWorkspaceImage = "cloudex/workspace:local"

type Settings struct {
	SSHHost            string
	AgentPublicAddress string
	WorkspaceImage     string
}

func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var settings Settings
	err := s.db.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT value FROM meta WHERE key='setting.ssh_host'), ''),
 COALESCE((SELECT value FROM meta WHERE key='setting.agent_public_address'), ''),
 COALESCE((SELECT value FROM meta WHERE key='setting.workspace_image'), ?)`, DefaultWorkspaceImage).
		Scan(&settings.SSHHost, &settings.AgentPublicAddress, &settings.WorkspaceImage)
	return settings, err
}

func (s *Store) SetAccessSettings(ctx context.Context, sshHost, agentAddress string) error {
	return s.PatchAccessSettings(ctx, &sshHost, &agentAddress)
}

// PatchAccessSettings updates only the supplied addresses. An empty string clears an address.
func (s *Store) PatchAccessSettings(ctx context.Context, sshHost, agentAddress *string) error {
	return s.patchSettingsPair(ctx, "setting.ssh_host", sshHost, "setting.agent_public_address", agentAddress)
}

func (s *Store) SetWorkspaceImage(ctx context.Context, image string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES('setting.workspace_image',?)
 ON CONFLICT (key) DO UPDATE SET value=excluded.value`, image)
	return err
}

type CodexSettings struct {
	ConfigTOML string `json:"config_toml"`
	AgentsMD   string `json:"agents_md"`
}

func (s *Store) CodexSettings(ctx context.Context) (CodexSettings, error) {
	var settings CodexSettings
	err := s.db.QueryRowContext(ctx, `SELECT
 COALESCE((SELECT value FROM meta WHERE key='setting.codex_config_toml'), ''),
 COALESCE((SELECT value FROM meta WHERE key='setting.codex_agents_md'), '')`).
		Scan(&settings.ConfigTOML, &settings.AgentsMD)
	return settings, err
}

func (s *Store) SetCodexSettings(ctx context.Context, settings CodexSettings) error {
	return s.PatchCodexSettings(ctx, &settings.ConfigTOML, &settings.AgentsMD)
}

// PatchCodexSettings atomically updates only the supplied startup files.
func (s *Store) PatchCodexSettings(ctx context.Context, configTOML, agentsMD *string) error {
	return s.patchSettingsPair(ctx, "setting.codex_config_toml", configTOML, "setting.codex_agents_md", agentsMD)
}

func (s *Store) patchSettingsPair(ctx context.Context, firstKey string, first *string, secondKey string, second *string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta(key,value)
 SELECT column1,column2 FROM (VALUES (?,?),(?,?)) WHERE column2 IS NOT NULL
 ON CONFLICT (key) DO UPDATE SET value=excluded.value`, firstKey, first, secondKey, second)
	return err
}

func (s *Store) DesiredWorkspaceImages(ctx context.Context, hostID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE((SELECT value FROM meta WHERE key='setting.workspace_image'), ?) AS image
 UNION SELECT image FROM workspaces WHERE assigned_host_id=? AND deleted_at IS NULL ORDER BY image`, DefaultWorkspaceImage, hostID)
	return collect(rows, err, func(r scanner) (image string, err error) {
		err = r.Scan(&image)
		return image, err
	})
}

func (s *Store) AgentHostID(ctx context.Context) (string, error) {
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO meta VALUES('gateway.agent_host_id',?)`, uuid.New().URN()); err != nil {
		return "", err
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='gateway.agent_host_id'`).Scan(&id)
	return id, err
}
