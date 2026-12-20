ALTER TABLE shares ADD COLUMN upload_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE share_submissions ADD COLUMN submitted_by TEXT REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX idx_submissions_page ON share_submissions(owner_id, created_at DESC, id DESC);

-- Incoming submissions alert the owner in the drive only.
DROP TRIGGER notify_fanout ON notify_events;
CREATE TRIGGER notify_fanout AFTER INSERT ON notify_events
FOR EACH ROW WHEN (NEW.event_type NOT IN ('email.failed','webhook.failed','report.reviewed','appeal.reviewed','share.submitted'))
EXECUTE FUNCTION notify_fanout();
