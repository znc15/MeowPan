-- MeowPan Core Schema (SQLite dialect, mirrors postgres/001_init.sql)

CREATE TABLE IF NOT EXISTS groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    default_policy_id TEXT NOT NULL,
    quota_limit_bytes INTEGER NOT NULL DEFAULT 53687091200,
    max_file_size_bytes INTEGER NOT NULL DEFAULT 5368709120,
    trash_retention_days INTEGER NOT NULL DEFAULT 30,
    share_enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS storage_policies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    driver TEXT NOT NULL, -- local | s3
    region TEXT NOT NULL DEFAULT 'local',
    endpoint TEXT NOT NULL DEFAULT '',
    bucket TEXT NOT NULL DEFAULT '',
    prefix TEXT NOT NULL DEFAULT '',
    secret_ref TEXT NOT NULL DEFAULT '',
    max_file_size_bytes INTEGER NOT NULL DEFAULT 5368709120,
    allowed_mime_types TEXT NOT NULL DEFAULT '[]',
    capabilities_json TEXT NOT NULL DEFAULT '{}',
    options_json TEXT NOT NULL DEFAULT '{}',
    is_default INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    quota_total_bytes INTEGER NOT NULL DEFAULT 107374182400,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    bio TEXT NOT NULL DEFAULT '',
    avatar_text TEXT NOT NULL DEFAULT 'MP',
    avatar_bg TEXT NOT NULL DEFAULT '#0B57D0',
    password_hash TEXT NOT NULL DEFAULT '',
    group_id TEXT NOT NULL REFERENCES groups(id),
    role TEXT NOT NULL DEFAULT 'user', -- user | operator | admin
    status TEXT NOT NULL DEFAULT 'active', -- active | disabled
    two_fa_enabled INTEGER NOT NULL DEFAULT 0,
    quota_limit_bytes INTEGER NOT NULL DEFAULT 53687091200,
    quota_used_bytes INTEGER NOT NULL DEFAULT 0,
    quota_reserved_bytes INTEGER NOT NULL DEFAULT 0,
    preferences_json TEXT NOT NULL DEFAULT '{}',
    last_ip TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    csrf_token TEXT NOT NULL,
    device TEXT NOT NULL DEFAULT '',
    ip_masked TEXT NOT NULL DEFAULT '',
    remember_me INTEGER NOT NULL DEFAULT 0,
    last_auth_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    idle_expires_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS user_identities (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_key TEXT NOT NULL,
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    email_verified INTEGER NOT NULL DEFAULT 0,
    tenant_id TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(provider_key, issuer, subject)
);
CREATE INDEX IF NOT EXISTS idx_identities_user ON user_identities(user_id);

CREATE TABLE IF NOT EXISTS objects (
    id TEXT PRIMARY KEY,
    policy_id TEXT NOT NULL REFERENCES storage_policies(id),
    storage_key TEXT NOT NULL UNIQUE,
    size_bytes INTEGER NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    ref_count INTEGER NOT NULL DEFAULT 1,
    purge_after TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    space_id TEXT NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id TEXT NOT NULL DEFAULT 'root',
    display_name TEXT NOT NULL,
    normalized_name TEXT NOT NULL,
    kind TEXT NOT NULL, -- folder | file
    file_type TEXT NOT NULL DEFAULT 'doc', -- folder | image | pdf | doc | code | video | archive
    media_kind TEXT NOT NULL DEFAULT '', -- video | audio | ''
    version INTEGER NOT NULL DEFAULT 1,
    object_id TEXT REFERENCES objects(id),
    policy_id TEXT NOT NULL REFERENCES storage_policies(id),
    size_bytes INTEGER NOT NULL DEFAULT 0,
    sha256 TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    mime_type TEXT NOT NULL DEFAULT '',
    tags_json TEXT NOT NULL DEFAULT '[]',
    custom_meta_json TEXT NOT NULL DEFAULT '{}',
    starred INTEGER NOT NULL DEFAULT 0,
    locked INTEGER NOT NULL DEFAULT 0,
    folder_color TEXT NOT NULL DEFAULT '',
    folder_emoji TEXT NOT NULL DEFAULT '',
    original_parent_id TEXT NOT NULL DEFAULT '',
    deleted_root_id TEXT NOT NULL DEFAULT '',
    deleted_at TEXT,
    purge_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_nodes_owner_parent ON nodes(owner_id, parent_id, deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_nodes_unique_active_name ON nodes(owner_id, parent_id, normalized_name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_nodes_owner_updated ON nodes(owner_id, updated_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS node_versions (
    id TEXT PRIMARY KEY,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    version_no INTEGER NOT NULL,
    object_id TEXT REFERENCES objects(id),
    size_bytes INTEGER NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    author_id TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    UNIQUE(node_id, version_no)
);

CREATE TABLE IF NOT EXISTS upload_sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id TEXT NOT NULL DEFAULT 'root',
    display_name TEXT NOT NULL,
    normalized_name TEXT NOT NULL,
    policy_id TEXT NOT NULL REFERENCES storage_policies(id),
    storage_key TEXT NOT NULL,
    driver_upload_id TEXT NOT NULL DEFAULT '',
    total_size_bytes INTEGER NOT NULL,
    chunk_size_bytes INTEGER NOT NULL DEFAULT 8388608,
    confirmed_bytes INTEGER NOT NULL DEFAULT 0,
    mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
    operation_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'open', -- open | completed | canceled | expired
    result_node_id TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_uploads_user ON upload_sessions(user_id, status);

CREATE TABLE IF NOT EXISTS upload_parts (
    upload_id TEXT NOT NULL REFERENCES upload_sessions(id) ON DELETE CASCADE,
    part_no INTEGER NOT NULL,
    size_bytes INTEGER NOT NULL,
    etag TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    PRIMARY KEY(upload_id, part_no)
);

CREATE TABLE IF NOT EXISTS quota_reservations (
    operation_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bytes INTEGER NOT NULL,
    status TEXT NOT NULL, -- reserved | committed | released
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS shares (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL DEFAULT '',
    token_enc TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL DEFAULT '',
    has_password INTEGER NOT NULL DEFAULT 0,
    allow_preview INTEGER NOT NULL DEFAULT 1,
    allow_download INTEGER NOT NULL DEFAULT 1,
    expires_at TEXT,
    revoked_at TEXT,
    views INTEGER NOT NULL DEFAULT 0,
    downloads INTEGER NOT NULL DEFAULT 0,
    auth_version INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_shares_owner ON shares(owner_id);
CREATE INDEX IF NOT EXISTS idx_shares_node ON shares(node_id);

CREATE TABLE IF NOT EXISTS jobs (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    status TEXT NOT NULL, -- queued | running | paused | succeeded | failed | canceled
    stage TEXT NOT NULL DEFAULT 'queued',
    attempt INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 5,
    lease_until TEXT,
    progress INTEGER NOT NULL DEFAULT 0,
    payload_json TEXT NOT NULL DEFAULT '{}',
    result_json TEXT NOT NULL DEFAULT '{}',
    error_code TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_jobs_status_lease ON jobs(status, lease_until);
CREATE INDEX IF NOT EXISTS idx_jobs_user ON jobs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS outbox_events (
    id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    payload_json TEXT NOT NULL DEFAULT '{}',
    published_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_outbox_unpub ON outbox_events(published_at, created_at);

CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY,
    occurred_at TEXT NOT NULL,
    level TEXT NOT NULL DEFAULT 'info', -- info | warn | error
    service TEXT NOT NULL DEFAULT 'api',
    storage_backend TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    actor_id TEXT NOT NULL DEFAULT '',
    actor_role TEXT NOT NULL DEFAULT '',
    target_type TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    trace_id TEXT NOT NULL DEFAULT '',
    error_code TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0,
    details_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_audit_time ON audit_logs(occurred_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_req ON audit_logs(request_id);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    idem_key TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    response_body TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY(idem_key, actor_id, method, path)
);

CREATE TABLE IF NOT EXISTS oauth_providers (
    provider_key TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    purpose TEXT NOT NULL, -- login | drive
    protocol TEXT NOT NULL, -- oidc | oauth2
    issuer TEXT NOT NULL DEFAULT '',
    auth_url TEXT NOT NULL,
    token_url TEXT NOT NULL,
    userinfo_url TEXT NOT NULL DEFAULT '',
    jwks_url TEXT NOT NULL DEFAULT '',
    revoke_url TEXT NOT NULL DEFAULT '',
    client_id TEXT NOT NULL DEFAULT '',
    secret_ref TEXT NOT NULL DEFAULT '',
    redirect_uri TEXT NOT NULL DEFAULT '',
    scopes_json TEXT NOT NULL DEFAULT '[]',
    pkce_enabled INTEGER NOT NULL DEFAULT 1,
    nonce_enabled INTEGER NOT NULL DEFAULT 1,
    tenant_whitelist_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_states (
    state_hash TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    user_id TEXT NOT NULL DEFAULT '',
    provider_key TEXT NOT NULL,
    purpose TEXT NOT NULL, -- login | bind | drive
    redirect_uri TEXT NOT NULL,
    return_to TEXT NOT NULL DEFAULT '/',
    code_verifier_enc TEXT NOT NULL,
    nonce TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    consumed_at TEXT,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cloud_connections (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_key TEXT NOT NULL,
    remote_subject TEXT NOT NULL,
    remote_email TEXT NOT NULL DEFAULT '',
    remote_name TEXT NOT NULL DEFAULT '',
    scopes_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'connected', -- pending | connected | reauth_required | disconnecting | disconnected
    token_ciphertext TEXT NOT NULL DEFAULT '',
    token_nonce TEXT NOT NULL DEFAULT '',
    wrapped_dek TEXT NOT NULL DEFAULT '',
    key_version TEXT NOT NULL DEFAULT 'v1',
    record_version INTEGER NOT NULL DEFAULT 1,
    access_expires_at TEXT,
    refresh_lease_until TEXT,
    revoke_attempts INTEGER NOT NULL DEFAULT 0,
    last_error_code TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(user_id, provider_key, remote_subject)
);
CREATE INDEX IF NOT EXISTS idx_cloud_conn_user ON cloud_connections(user_id);

CREATE TABLE IF NOT EXISTS remote_items (
    proxy_id TEXT PRIMARY KEY,
    connection_id TEXT NOT NULL REFERENCES cloud_connections(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    remote_file_id TEXT NOT NULL,
    resource_key TEXT NOT NULL DEFAULT '',
    parent_remote_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    mime_type TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    modified_time TEXT NOT NULL DEFAULT '',
    remote_version TEXT NOT NULL DEFAULT '',
    capabilities_json TEXT NOT NULL DEFAULT '{}',
    trashed INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(connection_id, remote_file_id)
);
CREATE INDEX IF NOT EXISTS idx_remote_items_conn ON remote_items(connection_id, parent_remote_id);

CREATE TABLE IF NOT EXISTS rate_limit_buckets (
    bucket_key TEXT PRIMARY KEY,
    count INTEGER NOT NULL,
    window_reset_at TEXT NOT NULL
);
