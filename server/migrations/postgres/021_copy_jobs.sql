-- Job payloads and outbox messages are public to the task owner. Keep source
-- snapshots and reservations separate from those DTOs and discard on publish.
CREATE TABLE copy_plans (
    job_id TEXT PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    plan_json TEXT NOT NULL,
    operation_id TEXT NOT NULL DEFAULT '',
    share_id TEXT NOT NULL DEFAULT '',
    auth_version INTEGER NOT NULL DEFAULT 0
);

-- A new attempt uses new keys for unfinished files. Only a completed write
-- can be reused, even if the previous worker died during object I/O.
CREATE TABLE copy_stages (
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    attempt INTEGER NOT NULL,
    position INTEGER NOT NULL,
    policy_id TEXT NOT NULL REFERENCES storage_policies(id),
    storage_key TEXT NOT NULL UNIQUE,
    object_json TEXT NOT NULL DEFAULT '',
    discarded INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (job_id, attempt, position)
);
CREATE INDEX idx_copy_cleanup ON copy_stages(job_id) WHERE discarded=1 OR object_json='';
CREATE INDEX idx_jobs_updated ON jobs(updated_at, user_id);
CREATE INDEX idx_jobs_transfers ON jobs(user_id,created_at DESC,id DESC)
    WHERE kind IN ('file_copy','share_save');
