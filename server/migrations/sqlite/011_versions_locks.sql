ALTER TABLE nodes ADD COLUMN history_limit INTEGER NOT NULL DEFAULT 10 CHECK (history_limit BETWEEN 0 AND 100);

-- Metadata edits also advance nodes.version. Only the latest content row is current.
CREATE VIEW file_history AS
SELECT v.id, v.node_id, v.version_no, v.object_id, v.size_bytes
FROM node_versions v
WHERE EXISTS (
    SELECT 1 FROM node_versions newer
    WHERE newer.node_id = v.node_id AND newer.version_no > v.version_no
);

-- Legacy stream writes only charged the current file and dropped the preceding reference.
WITH history AS (
    SELECT n.owner_id, SUM(h.size_bytes) AS bytes
    FROM file_history h JOIN nodes n ON n.id = h.node_id
    GROUP BY n.owner_id
)
UPDATE users SET quota_used_bytes = quota_used_bytes + history.bytes
FROM history WHERE users.id = history.owner_id;

WITH refs AS (
    SELECT id AS node_id, object_id FROM nodes WHERE object_id IS NOT NULL
    UNION
    SELECT node_id, object_id FROM node_versions WHERE object_id IS NOT NULL
), counts AS (
    SELECT object_id, COUNT(*) AS total FROM refs GROUP BY object_id
)
UPDATE objects SET ref_count = counts.total, purge_after = NULL
FROM counts WHERE objects.id = counts.object_id;

-- The virtual DAV root uses node_id = 'root', scoped to the owner.
CREATE TABLE dav_locks (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL,
    account_id TEXT NOT NULL REFERENCES webdav_accounts(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    depth TEXT NOT NULL CHECK (depth IN ('0', 'infinity')),
    expires_at BIGINT NOT NULL,
    PRIMARY KEY (user_id, node_id)
);
CREATE INDEX idx_dav_locks_account ON dav_locks(account_id);
