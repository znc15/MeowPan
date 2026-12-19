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

CREATE TRIGGER sync_node_insert AFTER INSERT ON nodes
WHEN EXISTS (SELECT 1 FROM users WHERE id = NEW.owner_id)
BEGIN
    INSERT INTO sync_heads (owner_id, seq) VALUES (NEW.owner_id, 1)
    ON CONFLICT(owner_id) DO UPDATE SET seq = seq + 1;
    INSERT INTO sync_changes (owner_id, node_id, seq)
    VALUES (NEW.owner_id, NEW.id, (SELECT seq FROM sync_heads WHERE owner_id = NEW.owner_id))
    ON CONFLICT(owner_id, node_id) DO UPDATE SET seq = excluded.seq;
END;

CREATE TRIGGER sync_node_update AFTER UPDATE ON nodes
WHEN EXISTS (SELECT 1 FROM users WHERE id = NEW.owner_id)
BEGIN
    INSERT INTO sync_heads (owner_id, seq) VALUES (NEW.owner_id, 1)
    ON CONFLICT(owner_id) DO UPDATE SET seq = seq + 1;
    INSERT INTO sync_changes (owner_id, node_id, seq)
    VALUES (NEW.owner_id, NEW.id, (SELECT seq FROM sync_heads WHERE owner_id = NEW.owner_id))
    ON CONFLICT(owner_id, node_id) DO UPDATE SET seq = excluded.seq;
END;

CREATE TRIGGER sync_node_delete AFTER DELETE ON nodes
WHEN EXISTS (SELECT 1 FROM users WHERE id = OLD.owner_id)
BEGIN
    INSERT INTO sync_heads (owner_id, seq) VALUES (OLD.owner_id, 1)
    ON CONFLICT(owner_id) DO UPDATE SET seq = seq + 1;
    INSERT INTO sync_changes (owner_id, node_id, seq)
    VALUES (OLD.owner_id, OLD.id, (SELECT seq FROM sync_heads WHERE owner_id = OLD.owner_id))
    ON CONFLICT(owner_id, node_id) DO UPDATE SET seq = excluded.seq;
END;
