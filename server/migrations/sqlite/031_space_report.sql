CREATE INDEX idx_space_files ON nodes(owner_id, deleted_at, file_type, size_bytes, id)
    WHERE kind = 'file';

CREATE INDEX idx_space_duplicates ON nodes(owner_id, size_bytes, LOWER(TRIM(sha256)), id)
    WHERE kind = 'file' AND deleted_at IS NULL AND sha256 <> '' AND TRIM(sha256) <> '';

CREATE INDEX idx_space_largest ON nodes(owner_id, size_bytes DESC, updated_at DESC, id DESC)
    WHERE kind = 'file' AND deleted_at IS NULL;
