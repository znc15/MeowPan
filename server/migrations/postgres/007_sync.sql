-- Keep only the latest change per node. The owner's head advances in the
-- writer transaction, so readers never skip a late commit from another writer.
CREATE TABLE sync_heads (
    owner_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    seq BIGINT NOT NULL
);
CREATE TABLE sync_changes (
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL,
    seq BIGINT NOT NULL,
    PRIMARY KEY (owner_id, node_id),
    UNIQUE (owner_id, seq)
);

INSERT INTO sync_changes (owner_id, node_id, seq)
SELECT owner_id, id, ROW_NUMBER() OVER (PARTITION BY owner_id ORDER BY id)
FROM nodes;
INSERT INTO sync_heads (owner_id, seq)
SELECT owner_id, MAX(seq) FROM sync_changes GROUP BY owner_id;

CREATE FUNCTION sync_note_change() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    uid TEXT;
    nid TEXT;
    pos BIGINT;
BEGIN
    IF TG_OP = 'DELETE' THEN
        uid := OLD.owner_id;
        nid := OLD.id;
        IF NOT EXISTS (SELECT 1 FROM users WHERE id = uid) THEN
            RETURN NULL;
        END IF;
    ELSE
        uid := NEW.owner_id;
        nid := NEW.id;
    END IF;
    INSERT INTO sync_heads (owner_id, seq) VALUES (uid, 1)
    ON CONFLICT(owner_id) DO UPDATE SET seq = sync_heads.seq + 1
    RETURNING seq INTO pos;
    INSERT INTO sync_changes (owner_id, node_id, seq) VALUES (uid, nid, pos)
    ON CONFLICT(owner_id, node_id) DO UPDATE SET seq = excluded.seq;
    RETURN NULL;
END;
$$;

CREATE TRIGGER sync_node_change AFTER INSERT OR UPDATE OR DELETE ON nodes
FOR EACH ROW EXECUTE FUNCTION sync_note_change();
