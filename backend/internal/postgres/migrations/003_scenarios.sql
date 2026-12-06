CREATE TABLE IF NOT EXISTS activity_outcomes (
    operation_id text PRIMARY KEY REFERENCES activity_operations (id),
    status integer NOT NULL CHECK (status BETWEEN 100 AND 599)
);

CREATE TABLE IF NOT EXISTS activity_recommendations (
    operation_id text PRIMARY KEY REFERENCES activity_operations (id),
    allowed boolean NOT NULL
);

CREATE TABLE IF NOT EXISTS scenario_runs (
    id text PRIMARY KEY,
    session_id text NOT NULL UNIQUE REFERENCES activity_sessions (id),
    dataset text NOT NULL CHECK (dataset IN ('operator', 'synthetic')),
    metadata jsonb NOT NULL,
    report jsonb
);

CREATE TABLE IF NOT EXISTS scenario_expectations (
    run_id text PRIMARY KEY REFERENCES scenario_runs (id),
    labels jsonb NOT NULL
);
