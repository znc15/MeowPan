CREATE TABLE offline_nodes (
    id TEXT PRIMARY KEY,
    config_json TEXT NOT NULL,
    credential TEXT NOT NULL DEFAULT '',
    checked_at TEXT NOT NULL DEFAULT '',
    health TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

INSERT INTO offline_nodes(id, config_json, updated_at)
VALUES('legacy-aria2', '{"name":"Aria2","engine":"aria2","enabled":true,"group_ids":[]}', '');

CREATE TABLE offline_runs (
    job_id TEXT PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    run_id TEXT NOT NULL UNIQUE,
    node_id TEXT NOT NULL,
    sealed_node TEXT NOT NULL,
    remote_id TEXT NOT NULL DEFAULT '',
    suspended INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE offline_saved (
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    relative_path TEXT NOT NULL,
    node_id TEXT NOT NULL,
    PRIMARY KEY (job_id, relative_path)
);

CREATE TABLE offline_seeds (
    job_id TEXT PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
    sealed_torrent TEXT NOT NULL
);
