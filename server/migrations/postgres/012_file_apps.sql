CREATE TABLE file_media (
    object_id TEXT PRIMARY KEY REFERENCES objects(id) ON DELETE CASCADE,
    metadata_json TEXT NOT NULL,
    thumbnail BYTEA
);

CREATE TABLE wopi_sessions (
    id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    share_id TEXT REFERENCES shares(id) ON DELETE CASCADE,
    share_version INTEGER NOT NULL,
    can_write INTEGER NOT NULL,
    expires_ms BIGINT NOT NULL
);
CREATE INDEX idx_wopi_expiry ON wopi_sessions(expires_ms);

CREATE TABLE wopi_locks (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    lock_value TEXT NOT NULL,
    version INTEGER NOT NULL,
    expires_ms BIGINT NOT NULL
);
