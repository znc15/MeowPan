ALTER TABLE abuse_reports ADD COLUMN owner_message TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_reports_owner_time ON abuse_reports(owner_id, reviewed_at, id)
    WHERE status IN ('resolved','revoked');

CREATE TABLE report_appeals (
    report_id TEXT NOT NULL PRIMARY KEY REFERENCES abuse_reports(id),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','rejected')),
    reason TEXT NOT NULL,
    result TEXT NOT NULL DEFAULT '',
    reviewer_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    reviewed_at TEXT
);
CREATE INDEX idx_appeals_status_time ON report_appeals(status, created_at);

-- Moderation events are inbox-only, including for subscribed accounts.
DROP TRIGGER notify_fanout ON notify_events;
CREATE TRIGGER notify_fanout AFTER INSERT ON notify_events
FOR EACH ROW WHEN (NEW.event_type NOT IN ('email.failed','webhook.failed','report.reviewed','appeal.reviewed'))
EXECUTE FUNCTION notify_fanout();
