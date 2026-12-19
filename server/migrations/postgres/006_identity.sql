ALTER TABLE sessions ADD COLUMN account_set TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN parked INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_sessions_account_set ON sessions(account_set) WHERE account_set <> '';

CREATE TABLE registration_codes (
    email TEXT PRIMARY KEY,
    code_enc TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
