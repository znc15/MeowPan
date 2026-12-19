CREATE TABLE abuse_reports (
    id TEXT PRIMARY KEY,
    share_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    target TEXT NOT NULL,
    reason TEXT NOT NULL,
    description TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    resolution TEXT NOT NULL DEFAULT '',
    reviewer_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    reviewed_at TEXT
);
CREATE INDEX idx_reports_status_time ON abuse_reports(status,created_at);

CREATE TABLE audit_archives (
    id TEXT PRIMARY KEY,
    before_date TEXT NOT NULL,
    created_at TEXT NOT NULL,
    created_by TEXT NOT NULL,
    event_count BIGINT NOT NULL
);
ALTER TABLE audit_logs ADD COLUMN archive_id TEXT;
CREATE INDEX idx_audit_archive_time ON audit_logs(archive_id,occurred_at);

ALTER TABLE system_settings ADD COLUMN revision BIGINT NOT NULL DEFAULT 1;
CREATE TABLE announcement_reads (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    revision TEXT NOT NULL
);
