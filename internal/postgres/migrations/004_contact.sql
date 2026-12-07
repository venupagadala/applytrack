-- Recruiter contact for each application.
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS contact_name  TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS contact_email TEXT NOT NULL DEFAULT '';
