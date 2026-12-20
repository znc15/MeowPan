ALTER TABLE audit_logs ADD COLUMN file_operation_id TEXT;
CREATE INDEX idx_audit_file_operations ON audit_logs(actor_id, file_operation_id)
    WHERE file_operation_id IS NOT NULL;
CREATE INDEX idx_audit_file_history ON audit_logs(actor_id, occurred_at DESC, id DESC)
    WHERE target_type = 'node' AND error_code = '' AND archive_id IS NULL;
