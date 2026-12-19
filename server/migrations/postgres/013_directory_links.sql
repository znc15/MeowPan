UPDATE direct_links
SET revoked_at = (SELECT deleted_at FROM nodes WHERE id = direct_links.node_id)
WHERE revoked_at IS NULL AND node_id IN (SELECT id FROM nodes WHERE deleted_at IS NOT NULL);

CREATE FUNCTION revoke_trashed_direct_links() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    UPDATE direct_links SET revoked_at = NEW.deleted_at
    WHERE node_id = NEW.id AND revoked_at IS NULL;
    RETURN NULL;
END;
$$;

CREATE TRIGGER revoke_trashed_direct_links AFTER UPDATE OF deleted_at ON nodes
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION revoke_trashed_direct_links();
