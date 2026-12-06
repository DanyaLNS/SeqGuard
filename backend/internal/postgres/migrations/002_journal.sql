CREATE TABLE IF NOT EXISTS activity_sessions (
    id text PRIMARY KEY,
    last_sequence bigint NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS activity_connections (
    id text PRIMARY KEY,
    session_id text NOT NULL REFERENCES activity_sessions (id),
    opened_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    client_context jsonb NOT NULL,
    UNIQUE (session_id, id)
);

CREATE TABLE IF NOT EXISTS activity_operations (
    id text PRIMARY KEY,
    session_id text NOT NULL REFERENCES activity_sessions (id),
    connection_id text,
    protocol text NOT NULL CHECK (protocol IN ('http', 'websocket')),
    kind text NOT NULL CHECK (kind IN ('read', 'update')),
    client_context jsonb,
    UNIQUE (session_id, id),
    FOREIGN KEY (session_id, connection_id) REFERENCES activity_connections (session_id, id),
    CHECK (
        (protocol = 'http' AND connection_id IS NULL AND client_context IS NOT NULL)
        OR (protocol = 'websocket' AND connection_id IS NOT NULL AND client_context IS NULL)
    )
);

CREATE TABLE IF NOT EXISTS activity_events (
    session_id text NOT NULL,
    operation_id text NOT NULL,
    sequence bigint NOT NULL,
    registered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    direction text NOT NULL CHECK (direction IN ('incoming', 'outgoing')),
    payload_bytes integer NOT NULL CHECK (payload_bytes >= 0),
    PRIMARY KEY (session_id, sequence),
    UNIQUE (operation_id, direction),
    FOREIGN KEY (session_id, operation_id) REFERENCES activity_operations (session_id, id)
);
