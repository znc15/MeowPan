CREATE TABLE IF NOT EXISTS system_settings (
    key TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT ''
);

ALTER TABLE groups ADD COLUMN IF NOT EXISTS drive_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS webdav_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS speed_limit_kbps INTEGER NOT NULL DEFAULT 0;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS allow_remote_download INTEGER NOT NULL DEFAULT 1;

CREATE INDEX IF NOT EXISTS idx_sessions_user_auth ON sessions(user_id, last_auth_at);
CREATE INDEX IF NOT EXISTS idx_nodes_deleted_root ON nodes(deleted_root_id, owner_id);
CREATE INDEX IF NOT EXISTS idx_nodes_policy ON nodes(policy_id);
CREATE INDEX IF NOT EXISTS idx_nodes_object ON nodes(object_id);
CREATE INDEX IF NOT EXISTS idx_versions_object ON node_versions(object_id);

-- Earlier releases allowed disabled or multiple defaults. Prefer the latest active default.
UPDATE storage_policies SET is_default = CASE WHEN id = (
    SELECT id FROM storage_policies WHERE enabled = 1
    ORDER BY is_default DESC, updated_at DESC, id LIMIT 1
) THEN 1 ELSE 0 END;
CREATE UNIQUE INDEX IF NOT EXISTS idx_one_default_policy ON storage_policies(is_default) WHERE is_default = 1;
