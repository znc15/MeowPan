ALTER TABLE notify_events ADD COLUMN upload_batch_id TEXT;
CREATE INDEX idx_notify_upload_batch ON notify_events(user_id, upload_batch_id, seq DESC)
    WHERE upload_batch_id IS NOT NULL;
