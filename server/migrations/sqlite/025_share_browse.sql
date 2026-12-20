CREATE INDEX idx_nodes_directory_name ON nodes(
    owner_id, parent_id, (CASE WHEN kind = 'folder' THEN 0 ELSE 1 END), LOWER(display_name), id
) WHERE deleted_at IS NULL;
