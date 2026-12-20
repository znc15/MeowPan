CREATE TABLE saved_searches (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    normalized_name TEXT NOT NULL,
    filters_json TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (owner_id, normalized_name)
);
