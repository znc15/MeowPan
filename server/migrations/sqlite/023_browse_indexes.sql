-- Match the default folder-first order in both directions, including the ID tie-breaker.
CREATE INDEX idx_nodes_folder_updated ON nodes(
    owner_id, parent_id, (CASE WHEN kind = 'folder' THEN 0 ELSE 1 END), updated_at DESC, id DESC
) WHERE deleted_at IS NULL;

CREATE INDEX idx_nodes_folder_tags ON nodes(owner_id, parent_id, tags_json)
    WHERE deleted_at IS NULL AND tags_json <> '[]';

CREATE INDEX idx_nodes_subfolders ON nodes(owner_id, parent_id, id)
    WHERE deleted_at IS NULL AND kind = 'folder';
