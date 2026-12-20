CREATE TABLE password_reset_tokens (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_password_reset_expires ON password_reset_tokens(expires_at);

CREATE FUNCTION invalidate_password_reset_tokens() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM password_reset_tokens WHERE user_id = NEW.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER invalidate_password_reset_tokens
AFTER UPDATE OF password_hash, email, status ON users
FOR EACH ROW
WHEN (
    OLD.password_hash IS DISTINCT FROM NEW.password_hash
    OR OLD.email IS DISTINCT FROM NEW.email
    OR (OLD.status IS DISTINCT FROM NEW.status AND NEW.status <> 'active')
)
EXECUTE FUNCTION invalidate_password_reset_tokens();
