-- Count physical bytes from the policy index without scanning object metadata.
CREATE INDEX idx_objects_policy_bytes ON objects(policy_id, size_bytes);
DROP INDEX idx_objects_policy;

-- Most files have an object and are already included in the first sum.
CREATE INDEX idx_nodes_unbacked_bytes ON nodes(policy_id, size_bytes)
    WHERE object_id IS NULL AND deleted_at IS NULL AND kind='file';
