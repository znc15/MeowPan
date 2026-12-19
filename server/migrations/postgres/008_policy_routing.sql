-- The group default always grants access, including for groups seeded after migration.
ALTER TABLE groups ADD COLUMN balance_region TEXT NOT NULL DEFAULT '';
ALTER TABLE groups ADD COLUMN allow_policy_migration INTEGER NOT NULL DEFAULT 0;
CREATE TABLE group_policies (
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    policy_id TEXT NOT NULL REFERENCES storage_policies(id),
    weight INTEGER CHECK (weight BETWEEN 0 AND 10000),
    PRIMARY KEY (group_id, policy_id)
);
CREATE TABLE folder_policies (
    node_id TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
    policy_id TEXT NOT NULL REFERENCES storage_policies(id) ON DELETE CASCADE
);
CREATE INDEX idx_objects_policy ON objects(policy_id);
CREATE INDEX idx_upload_sessions_policy ON upload_sessions(policy_id,status);

CREATE TABLE policy_batches (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    target_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    parent_id TEXT NOT NULL,
    root_name TEXT NOT NULL,
    source_path TEXT NOT NULL,
    reason TEXT NOT NULL,
    job_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX idx_policy_batches_actor ON policy_batches(actor_id,created_at);
CREATE TABLE policy_batch_items (
    batch_id TEXT NOT NULL REFERENCES policy_batches(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    name TEXT NOT NULL,
    node_id TEXT NOT NULL,
    node_version INTEGER NOT NULL,
    version_no INTEGER NOT NULL,
    source_id TEXT NOT NULL,
    source_stamp TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    status TEXT NOT NULL,
    message TEXT NOT NULL,
    PRIMARY KEY (batch_id, position)
);
