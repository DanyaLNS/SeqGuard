CREATE TABLE IF NOT EXISTS objects (
    id text PRIMARY KEY,
    state text NOT NULL,
    version bigint NOT NULL CHECK (version > 0)
);

INSERT INTO objects (id, state, version)
VALUES ('test-object', 'initial', 1)
ON CONFLICT (id) DO NOTHING;
