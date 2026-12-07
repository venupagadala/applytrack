-- Bookkeeping for automatic follow-up reminders.
ALTER TABLE applications
    ADD COLUMN IF NOT EXISTS nudge_count INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS nudged_at   TIMESTAMPTZ;
