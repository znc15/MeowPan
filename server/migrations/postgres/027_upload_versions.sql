CREATE OR REPLACE FUNCTION notify_upload() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO notify_events(user_id, event_key, event_type, resource_id, detail, occurred_at)
    SELECT u.id, 'upload:' || n.id ||
        CASE WHEN (NEW.payload_json::jsonb ->> 'upload_version')::bigint > 1
             THEN ':v' || (NEW.payload_json::jsonb ->> 'upload_version') ELSE '' END,
        NEW.event_type, n.id, n.display_name, NEW.created_at
    FROM nodes n JOIN notify_recipients u ON u.id=n.owner_id
    WHERE n.id=NEW.aggregate_id AND u.uploads
    ON CONFLICT(user_id, event_key) DO NOTHING;
    RETURN NEW;
END;
$$;
