ALTER TABLE shares ADD COLUMN collection_name TEXT NOT NULL DEFAULT '';

CREATE TABLE share_items (
    share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    PRIMARY KEY (share_id, node_id)
);
CREATE INDEX idx_share_items_node ON share_items(node_id, share_id);

CREATE FUNCTION detach_share_items() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    sid TEXT;
    next_node TEXT;
    stamp TEXT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        stamp := to_char(statement_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"');
    ELSE
        stamp := NEW.deleted_at;
    END IF;

    FOR sid IN
        SELECT s.id FROM shares s JOIN share_items i ON i.share_id = s.id
        WHERE i.node_id = OLD.id ORDER BY s.id FOR UPDATE OF s
    LOOP
        DELETE FROM share_items WHERE share_id = sid AND node_id = OLD.id;
        IF NOT FOUND THEN CONTINUE; END IF;

        SELECT i.node_id INTO next_node FROM share_items i JOIN nodes n ON n.id = i.node_id
        WHERE i.share_id = sid AND n.deleted_at IS NULL
        ORDER BY i.position, i.node_id LIMIT 1;

        UPDATE shares SET
            node_id = COALESCE(next_node, node_id),
            revoked_at = CASE WHEN next_node IS NULL THEN COALESCE(revoked_at, stamp) ELSE revoked_at END,
            auth_version = auth_version + 1,
            updated_at = stamp
        WHERE id = sid;
    END LOOP;
    RETURN OLD;
END;
$$;

-- Move the anchor before trash handlers revoke links by node_id.
CREATE TRIGGER detach_trashed_share_items AFTER UPDATE OF deleted_at ON nodes
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION detach_share_items();

-- Direct permanent deletion bypasses trash. Leave the last anchor to ON DELETE CASCADE.
CREATE TRIGGER detach_deleted_share_items BEFORE DELETE ON nodes
FOR EACH ROW EXECUTE FUNCTION detach_share_items();
