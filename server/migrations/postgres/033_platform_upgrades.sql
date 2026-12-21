ALTER TABLE users ADD COLUMN avatar_url TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_updated_at TEXT NOT NULL DEFAULT '';
ALTER TABLE groups ADD COLUMN options_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE password_reset_tokens ADD COLUMN code_hash TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS site_assets (
    slot TEXT PRIMARY KEY,
    content_type TEXT NOT NULL,
    data BYTEA NOT NULL,
    etag TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_avatars (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    content_type TEXT NOT NULL,
    data BYTEA NOT NULL,
    etag TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
