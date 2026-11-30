ALTER TABLE vms ADD COLUMN ssh_host_key TEXT NOT NULL DEFAULT '';

CREATE TABLE gateway_ssh_host_key (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    host_key TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
