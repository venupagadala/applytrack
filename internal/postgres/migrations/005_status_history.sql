-- One row per status an application has had, so its timeline survives later updates.
CREATE TABLE IF NOT EXISTS status_changes (
    id             BIGSERIAL PRIMARY KEY,
    application_id BIGINT      NOT NULL REFERENCES applications (id) ON DELETE CASCADE,
    from_status    TEXT        NOT NULL DEFAULT '',
    to_status      TEXT        NOT NULL,
    changed_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS status_changes_application_idx ON status_changes (application_id, changed_at);

-- Applications saved before history existed: every one was applied on applied_at, and
-- one that has moved on is recorded as reaching its current status at its last update,
-- the closest time known.
INSERT INTO status_changes (application_id, from_status, to_status, changed_at)
SELECT id, '', 'applied', applied_at FROM applications;

INSERT INTO status_changes (application_id, from_status, to_status, changed_at)
SELECT id, 'applied', status, GREATEST(updated_at, applied_at) FROM applications WHERE status <> 'applied';
