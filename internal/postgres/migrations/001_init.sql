CREATE TABLE IF NOT EXISTS applications (
    id          BIGSERIAL PRIMARY KEY,
    company     TEXT        NOT NULL,
    role        TEXT        NOT NULL,
    job_url     TEXT        NOT NULL DEFAULT '',
    source      TEXT        NOT NULL DEFAULT '',
    location    TEXT        NOT NULL DEFAULT '',
    status      TEXT        NOT NULL DEFAULT 'applied'
                CHECK (status IN ('applied','screening','interviewing','offer','rejected','withdrawn')),
    notes       TEXT        NOT NULL DEFAULT '',
    applied_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One row per job posting, so an agent retrying a save cannot create duplicates.
CREATE UNIQUE INDEX IF NOT EXISTS applications_job_url_key
    ON applications (job_url) WHERE job_url <> '';

CREATE INDEX IF NOT EXISTS applications_status_idx ON applications (status);
CREATE INDEX IF NOT EXISTS applications_applied_at_idx ON applications (applied_at DESC);
