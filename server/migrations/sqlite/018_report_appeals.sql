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
DROP TRIGGER notify_fanout;
CREATE TRIGGER notify_fanout AFTER INSERT ON notify_events
WHEN NEW.event_type NOT IN ('email.failed','webhook.failed','report.reviewed','appeal.reviewed')
BEGIN
    INSERT INTO notify_deliveries(event_seq, subscription_id)
    SELECT NEW.seq, s.id FROM notify_subscriptions s
    JOIN users u ON u.id=s.user_id
    WHERE s.user_id=NEW.user_id AND (
        (s.channel='email' AND s.destination=u.email) OR
        (s.channel='webhook' AND NEW.event_type IN ('file.uploaded','offline.succeeded','offline.failed'))
    );
END;
