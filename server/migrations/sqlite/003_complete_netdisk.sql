-- Version 003: seed independently of SeedDefaults (runs after migrations).
CREATE TABLE IF NOT EXISTS membership_plans (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, group_id TEXT NOT NULL,
 quota_bytes INTEGER NOT NULL, monthly_price_cents INTEGER NOT NULL, yearly_price_cents INTEGER NOT NULL,
 benefits_json TEXT NOT NULL DEFAULT '[]', enabled INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS storage_packs (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, quota_bytes INTEGER NOT NULL,
 price_cents INTEGER NOT NULL, duration_days INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS orders (
 id TEXT PRIMARY KEY, order_no TEXT UNIQUE NOT NULL, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 type TEXT NOT NULL, product_id TEXT NOT NULL, product_name TEXT NOT NULL, cycle TEXT NOT NULL,
 amount_cents INTEGER NOT NULL, status TEXT NOT NULL DEFAULT 'pending', payment_method TEXT NOT NULL DEFAULT '',
 quota_bytes INTEGER NOT NULL, group_id TEXT NOT NULL, duration_days INTEGER NOT NULL,
 created_at TEXT NOT NULL, paid_at TEXT, expires_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_orders_user ON orders(user_id,created_at DESC);
CREATE TABLE IF NOT EXISTS user_memberships (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, plan_id TEXT NOT NULL,
 status TEXT NOT NULL, starts_at TEXT NOT NULL, expires_at TEXT, auto_renew INTEGER NOT NULL DEFAULT 0,
 extra_quota_bytes INTEGER NOT NULL DEFAULT 0, base_group_id TEXT NOT NULL, base_quota_bytes INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS redeem_codes (
 id TEXT PRIMARY KEY, code TEXT UNIQUE NOT NULL, type TEXT NOT NULL, target_id TEXT NOT NULL DEFAULT '',
 quota_bytes INTEGER NOT NULL DEFAULT 0, duration_days INTEGER NOT NULL DEFAULT 0, max_uses INTEGER NOT NULL,
 used_count INTEGER NOT NULL DEFAULT 0, expires_at TEXT, enabled INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL
);
-- One grant per user and source, including after expiry. Refunding drops only the matching order grant.
CREATE TABLE IF NOT EXISTS billing_grants (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, source_id TEXT NOT NULL,
 plan_id TEXT NOT NULL, group_id TEXT NOT NULL, quota_bytes INTEGER NOT NULL, created_at TEXT NOT NULL,
 expires_at TEXT, term_cycle TEXT NOT NULL, term_days INTEGER NOT NULL, settled INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(user_id,source_id)
);
CREATE INDEX IF NOT EXISTS idx_grants_expiry ON billing_grants(expires_at);
CREATE TABLE IF NOT EXISTS api_tokens (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name TEXT NOT NULL, token_prefix TEXT NOT NULL, token_hash TEXT UNIQUE NOT NULL, scope TEXT NOT NULL,
 expires_at TEXT, last_used_at TEXT, revoked_at TEXT, created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS user_totp (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, secret_enc TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS webdav_accounts (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL,
 username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL, root_path TEXT NOT NULL, read_only INTEGER NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1, last_used_at TEXT, created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS direct_links (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE, token TEXT UNIQUE NOT NULL,
 downloads INTEGER NOT NULL DEFAULT 0, max_downloads INTEGER NOT NULL DEFAULT 0, expires_at TEXT, revoked_at TEXT, created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_links_node ON direct_links(node_id);
CREATE TABLE IF NOT EXISTS storage_oauth (
 id TEXT PRIMARY KEY, session_id TEXT NOT NULL, driver TEXT NOT NULL, data_enc TEXT NOT NULL, expires_at TEXT NOT NULL
);
INSERT INTO groups(id,name,default_policy_id,quota_limit_bytes,created_at) VALUES
 ('grp-pro','MeowPan Pro','pol-local',500000000000,'2026-12-16T00:00:00Z'),
 ('grp-ultra','MeowPan Ultra','pol-local',2000000000000,'2026-12-16T00:00:00Z')
 ON CONFLICT DO NOTHING;
INSERT INTO membership_plans(id,name,group_id,quota_bytes,monthly_price_cents,yearly_price_cents,benefits_json) VALUES
 ('plan-free','免费版','grp-user',50000000000,0,0,'["50 GB"]'),
 ('plan-pro','Pro 专业版','grp-pro',500000000000,1900,19000,'["500 GB"]'),
 ('plan-ultra','旗舰版','grp-ultra',2000000000000,4900,49000,'["2 TB"]')
 ON CONFLICT DO NOTHING;
INSERT INTO storage_packs(id,name,quota_bytes,price_cents) VALUES
 ('pack-100','100GB 扩容包',100000000000,0),
 ('pack-500','500GB 扩容包',500000000000,0),
 ('pack-2t','2TB 扩容包',2000000000000,0)
 ON CONFLICT DO NOTHING;
