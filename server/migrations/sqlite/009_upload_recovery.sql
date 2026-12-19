ALTER TABLE upload_sessions ADD COLUMN direct_upload INTEGER NOT NULL DEFAULT 0;
ALTER TABLE upload_sessions ADD COLUMN create_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_uploads_pending_key ON upload_sessions(user_id, create_key)
    WHERE status = 'open' AND create_key <> '';

UPDATE upload_sessions
SET confirmed_bytes = (SELECT COALESCE(SUM(size_bytes), 0) FROM upload_parts WHERE upload_id = upload_sessions.id)
WHERE status = 'open';
