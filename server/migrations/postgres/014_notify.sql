-- The source mutation, recipient selection and outbound queue commit together.
CREATE TABLE notify_events (
    seq BIGSERIAL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    event_key TEXT NOT NULL,
    event_type TEXT NOT NULL,
    resource_id TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '',
    occurred_at TEXT NOT NULL,
    read_at TEXT,
    UNIQUE(user_id, event_key)
);
CREATE INDEX notify_inbox ON notify_events(user_id, seq DESC);
CREATE INDEX notify_unread ON notify_events(user_id) WHERE read_at IS NULL;

CREATE TABLE notify_subscriptions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    channel TEXT NOT NULL CHECK (channel IN ('email','webhook')),
    destination TEXT NOT NULL,
    url_enc TEXT NOT NULL DEFAULT '',
    secret_enc TEXT NOT NULL DEFAULT '',
    UNIQUE(user_id, channel)
);

CREATE TABLE notify_codes (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email TEXT NOT NULL,
    code_enc TEXT NOT NULL,
    expires_at BIGINT NOT NULL
);

CREATE TABLE notify_deliveries (
    event_seq BIGINT NOT NULL REFERENCES notify_events(seq) ON DELETE CASCADE,
    subscription_id TEXT NOT NULL REFERENCES notify_subscriptions(id) ON DELETE CASCADE,
    attempts INTEGER NOT NULL DEFAULT 0,
    due_at BIGINT NOT NULL DEFAULT floor(extract(epoch FROM CURRENT_TIMESTAMP)),
    state TEXT NOT NULL DEFAULT 'pending',
    last_error TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(event_seq, subscription_id)
);
CREATE INDEX notify_due ON notify_deliveries(due_at, event_seq) WHERE state='pending';
CREATE INDEX notify_subscription ON notify_deliveries(subscription_id);

CREATE VIEW notify_recipients AS
SELECT id, email, COALESCE((preferences_json::jsonb->'notifications'->>'uploadDone')::boolean, true) AS uploads,
       COALESCE((preferences_json::jsonb->'notifications'->>'taskStatus')::boolean, true) AS tasks,
       COALESCE((preferences_json::jsonb->'notifications'->>'membershipExpiry')::boolean, true) AS membership,
       COALESCE((preferences_json::jsonb->'notifications'->>'securityLogin')::boolean, true) AS security_alerts
FROM users WHERE status='active';

CREATE FUNCTION notify_fanout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notify_deliveries(event_seq, subscription_id)
    SELECT NEW.seq, s.id FROM notify_subscriptions s
    JOIN users u ON u.id=s.user_id
    WHERE s.user_id=NEW.user_id AND (
        (s.channel='email' AND s.destination=u.email) OR
        (s.channel='webhook' AND NEW.event_type IN ('file.uploaded','offline.succeeded','offline.failed'))
    );
    RETURN NEW;
END;
$$;
CREATE TRIGGER notify_fanout AFTER INSERT ON notify_events
FOR EACH ROW WHEN (NEW.event_type NOT IN ('email.failed','webhook.failed'))
EXECUTE FUNCTION notify_fanout();

CREATE FUNCTION notify_upload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notify_events(user_id, event_key, event_type, resource_id, detail, occurred_at)
    SELECT u.id, 'upload:' || n.id, NEW.event_type, n.id, n.display_name, NEW.created_at
    FROM nodes n JOIN notify_recipients u ON u.id=n.owner_id
    WHERE n.id=NEW.aggregate_id AND u.uploads
    ON CONFLICT(user_id, event_key) DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER notify_upload AFTER INSERT ON outbox_events
FOR EACH ROW WHEN (NEW.event_type='file.uploaded')
EXECUTE FUNCTION notify_upload();

CREATE FUNCTION notify_task() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notify_events(user_id, event_key, event_type, resource_id, occurred_at)
    SELECT id, 'job:' || NEW.id || ':' || NEW.attempt || ':' || NEW.status, 'offline.' || NEW.status, NEW.id, NEW.updated_at
    FROM notify_recipients WHERE id=NEW.user_id AND tasks
    ON CONFLICT(user_id, event_key) DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER notify_task AFTER UPDATE OF status ON jobs
FOR EACH ROW WHEN (NEW.kind='offline_download' AND NEW.status<>OLD.status AND NEW.status IN ('succeeded','failed'))
EXECUTE FUNCTION notify_task();

CREATE FUNCTION notify_security() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notify_events(user_id, event_key, event_type, occurred_at)
    SELECT id, 'audit:' || NEW.id, NEW.action, NEW.occurred_at
    FROM notify_recipients WHERE id=NEW.actor_id AND security_alerts
    AND (NEW.action<>'auth.login' OR NOT EXISTS (
        SELECT 1 FROM sessions cur JOIN sessions prev ON prev.user_id=cur.user_id
        AND prev.device=cur.device AND prev.created_at<cur.created_at
        WHERE cur.id=NEW.target_id AND cur.user_id=NEW.actor_id AND cur.device<>''
    ))
    ON CONFLICT(user_id, event_key) DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER notify_security AFTER INSERT ON audit_logs
FOR EACH ROW WHEN (NEW.action IN ('auth.login','oauth.login','auth.password_change','auth.identity_unlink',
    'oauth.bind','totp.verify','totp.disable','token.create') AND NEW.error_code='')
EXECUTE FUNCTION notify_security();
