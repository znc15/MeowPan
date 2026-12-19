CREATE TABLE announcements (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    group_ids_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','withdrawn')),
    revision BIGINT NOT NULL DEFAULT 1,
    pinned INTEGER NOT NULL DEFAULT 0,
    popup INTEGER NOT NULL DEFAULT 0,
    starts_at TEXT,
    ends_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_announcements_schedule ON announcements(status,ends_at,starts_at);
CREATE INDEX idx_announcements_updated ON announcements(updated_at,id);

CREATE TABLE announcement_receipts (
    announcement_id TEXT NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    read_at TEXT NOT NULL,
    PRIMARY KEY (announcement_id,revision,user_id)
);
CREATE INDEX idx_announcement_receipts_user ON announcement_receipts(user_id);
