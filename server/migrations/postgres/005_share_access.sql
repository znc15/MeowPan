ALTER TABLE shares ADD COLUMN public_read INTEGER NOT NULL DEFAULT 1;
ALTER TABLE shares ADD COLUMN source_share_id TEXT REFERENCES shares(id) ON DELETE CASCADE;
ALTER TABLE shares ADD COLUMN source_version INTEGER;
CREATE INDEX idx_share_source ON shares(source_share_id);

CREATE TABLE share_acl (
    share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    subject_type TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    allow_mask INTEGER NOT NULL,
    deny_mask INTEGER NOT NULL,
    pinned INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(share_id, node_id, subject_type, subject_id)
);
CREATE INDEX idx_share_incoming ON share_acl(subject_type,subject_id,share_id);

-- Submissions belong to the owner's review queue even after the link is removed.
CREATE TABLE share_submissions (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    share_id TEXT NOT NULL,
    parent_id TEXT NOT NULL,
    object_id TEXT NOT NULL REFERENCES objects(id),
    display_name TEXT NOT NULL,
    file_type TEXT NOT NULL,
    media_kind TEXT NOT NULL,
    etag TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_share_review ON share_submissions(owner_id,share_id);
