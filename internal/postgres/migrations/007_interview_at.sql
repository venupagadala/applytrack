-- When the latest interview takes place. action_due is cleared once the user marks the
-- interview done, but the follow-up reminder still has to count from that day.
ALTER TABLE applications ADD COLUMN IF NOT EXISTS interview_at TIMESTAMPTZ;

UPDATE applications SET interview_at = action_due WHERE action = 'interview';
