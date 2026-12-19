ALTER TABLE shares ADD COLUMN collection_name TEXT NOT NULL DEFAULT '';

CREATE TABLE share_items (
    share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    PRIMARY KEY (share_id, node_id)
);
CREATE INDEX idx_share_items_node ON share_items(node_id, share_id);

-- Move the anchor before trash handlers revoke links by node_id.
CREATE TRIGGER detach_trashed_share_items AFTER UPDATE OF deleted_at ON nodes
WHEN OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
BEGIN
    UPDATE shares SET
        node_id = CASE WHEN node_id = NEW.id THEN COALESCE((
            SELECT i.node_id FROM share_items i
            WHERE i.share_id = shares.id AND i.node_id <> NEW.id
            ORDER BY i.position, i.node_id LIMIT 1
        ), node_id) ELSE node_id END,
        revoked_at = CASE WHEN NOT EXISTS (
            SELECT 1 FROM share_items i WHERE i.share_id = shares.id AND i.node_id <> NEW.id
        ) THEN COALESCE(revoked_at, NEW.deleted_at) ELSE revoked_at END,
        auth_version = auth_version + 1,
        updated_at = NEW.deleted_at
    WHERE id IN (SELECT share_id FROM share_items WHERE node_id = NEW.id);

    DELETE FROM share_items WHERE node_id = NEW.id;
END;

-- Direct permanent deletion bypasses trash. Leave the last anchor to ON DELETE CASCADE.
CREATE TRIGGER detach_deleted_share_items BEFORE DELETE ON nodes
BEGIN
    UPDATE shares SET
        node_id = CASE WHEN node_id = OLD.id THEN COALESCE((
            SELECT i.node_id FROM share_items i
            WHERE i.share_id = shares.id AND i.node_id <> OLD.id
            ORDER BY i.position, i.node_id LIMIT 1
        ), node_id) ELSE node_id END,
        auth_version = auth_version + 1,
        updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
    WHERE id IN (SELECT share_id FROM share_items WHERE node_id = OLD.id);
END;
