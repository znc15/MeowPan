CREATE TABLE share_prices (
 share_id TEXT PRIMARY KEY, price_cents BIGINT NOT NULL
);

-- Preserve the financial history independently of account deletion. Guest buyers have no user id.
CREATE TABLE billing_orders_v4 (
 id TEXT PRIMARY KEY, order_no TEXT UNIQUE NOT NULL, user_id TEXT NOT NULL,
 type TEXT NOT NULL, product_id TEXT NOT NULL, product_name TEXT NOT NULL, cycle TEXT NOT NULL,
 amount_cents BIGINT NOT NULL, status TEXT NOT NULL DEFAULT 'pending', payment_method TEXT NOT NULL DEFAULT '',
 quota_bytes BIGINT NOT NULL, group_id TEXT NOT NULL, duration_days INTEGER NOT NULL,
 created_at TEXT NOT NULL, paid_at TEXT, expires_at TEXT,
 product_version BIGINT NOT NULL DEFAULT 1, benefits_json TEXT NOT NULL DEFAULT '[]',
 request_key TEXT NOT NULL DEFAULT '', guest_id TEXT NOT NULL DEFAULT '',
 seller_id TEXT NOT NULL DEFAULT '', seller_points BIGINT NOT NULL DEFAULT 0, release_at TEXT,
 checkout_enc TEXT NOT NULL DEFAULT '', checkout_until TEXT, transaction_id TEXT NOT NULL DEFAULT '',
 refunded_cents BIGINT NOT NULL DEFAULT 0, review_by TEXT NOT NULL DEFAULT '', refund_request TEXT NOT NULL DEFAULT ''
);
INSERT INTO billing_orders_v4(id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,
 quota_bytes,group_id,duration_days,created_at,paid_at,expires_at,refunded_cents)
 SELECT id,order_no,user_id,type,product_id,product_name,cycle,amount_cents,status,payment_method,
 quota_bytes,group_id,duration_days,created_at,paid_at,expires_at,CASE WHEN status='refunded' THEN amount_cents ELSE 0 END FROM orders;
DROP TABLE orders;
ALTER TABLE billing_orders_v4 RENAME TO orders;
CREATE INDEX idx_orders_user ON orders(user_id,created_at DESC);
CREATE UNIQUE INDEX idx_order_request ON orders(user_id,request_key) WHERE request_key<>'';
CREATE UNIQUE INDEX idx_order_provider ON orders(payment_method,transaction_id) WHERE transaction_id<>'';
CREATE UNIQUE INDEX idx_share_buyer ON orders(product_id,user_id,guest_id)
 WHERE type='share' AND status IN ('pending','paid');
ALTER TABLE membership_plans ADD COLUMN product_version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE storage_packs ADD COLUMN product_version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE redeem_codes ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE redeem_codes ADD COLUMN points BIGINT NOT NULL DEFAULT 0;
-- The existing id is already the redemption index derived from the code.
UPDATE redeem_codes SET code=id;
CREATE TABLE billing_redemptions (
 code_id TEXT NOT NULL, user_id TEXT NOT NULL, redeemed_at TEXT NOT NULL, PRIMARY KEY(code_id,user_id)
);
INSERT INTO billing_redemptions(code_id,user_id,redeemed_at)
 SELECT source_id,user_id,created_at FROM billing_grants WHERE source_id LIKE 'rc-%';

CREATE TABLE payment_events (
 channel TEXT NOT NULL, event_id TEXT NOT NULL, order_id TEXT NOT NULL REFERENCES orders(id),
 transaction_id TEXT NOT NULL, refund_cents BIGINT NOT NULL, received_at TEXT NOT NULL,
 PRIMARY KEY(channel,event_id)
);
CREATE INDEX idx_payment_events_order ON payment_events(order_id);

-- One immutable transfer encodes equal debit and credit legs; reversal transfers swap the accounts.
CREATE TABLE point_transfers (
 id TEXT PRIMARY KEY, source_id TEXT NOT NULL, reason TEXT NOT NULL, debit TEXT NOT NULL,
 credit TEXT NOT NULL, points BIGINT NOT NULL CHECK(points>0), created_at TEXT NOT NULL, release_at TEXT,
 CHECK(debit<>credit)
);
CREATE INDEX idx_points_debit ON point_transfers(debit,created_at);
CREATE INDEX idx_points_credit ON point_transfers(credit,created_at);
CREATE VIEW point_entries AS
 SELECT id,source_id,reason,debit AS account,-points AS delta,created_at,release_at FROM point_transfers
 UNION ALL
 SELECT id,source_id,reason,credit AS account,points AS delta,created_at,release_at FROM point_transfers;
