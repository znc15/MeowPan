ALTER TABLE shares ADD COLUMN upload_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE share_submissions ADD COLUMN submitted_by TEXT REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX idx_submissions_page ON share_submissions(owner_id, created_at DESC, id DESC);

-- Incoming submissions alert the owner in the drive only.
DROP TRIGGER notify_fanout;
CREATE TRIGGER notify_fanout AFTER INSERT ON notify_events
WHEN NEW.event_type NOT IN ('email.failed','webhook.failed','report.reviewed','appeal.reviewed','share.submitted')
BEGIN
    INSERT INTO notify_deliveries(event_seq, subscription_id)
    SELECT NEW.seq, s.id FROM notify_subscriptions s
    JOIN users u ON u.id=s.user_id
    WHERE s.user_id=NEW.user_id AND (
        (s.channel='email' AND s.destination=u.email) OR
        (s.channel='webhook' AND NEW.event_type IN ('file.uploaded','offline.succeeded','offline.failed'))
    );
END;
