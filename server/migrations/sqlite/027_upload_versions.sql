DROP TRIGGER notify_upload;
CREATE TRIGGER notify_upload AFTER INSERT ON outbox_events
WHEN NEW.event_type='file.uploaded'
BEGIN
    INSERT INTO notify_events(user_id, event_key, event_type, resource_id, detail, occurred_at)
    SELECT u.id, 'upload:' || n.id ||
        CASE WHEN json_extract(NEW.payload_json, '$.upload_version') > 1
             THEN ':v' || json_extract(NEW.payload_json, '$.upload_version') ELSE '' END,
        NEW.event_type, n.id, n.display_name, NEW.created_at
    FROM nodes n JOIN notify_recipients u ON u.id=n.owner_id
    WHERE n.id=NEW.aggregate_id AND u.uploads
    ON CONFLICT(user_id, event_key) DO NOTHING;
END;
