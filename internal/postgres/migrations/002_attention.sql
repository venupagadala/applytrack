-- New pipeline stage between screening and interviewing.
ALTER TABLE applications DROP CONSTRAINT IF EXISTS applications_status_check;
ALTER TABLE applications ADD CONSTRAINT applications_status_check
    CHECK (status IN ('applied','screening','assessment','interviewing','offer','rejected','withdrawn'));

-- Something the user must do: reply to an email, take an assessment, attend an interview, follow up.
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS action      TEXT NOT NULL DEFAULT ''
        CHECK (action IN ('','reply','assessment','interview','follow_up')),
    ADD COLUMN IF NOT EXISTS action_note TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS action_due  TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS thread_url  TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS applications_attention_idx
    ON applications (action_due) WHERE action <> '';
