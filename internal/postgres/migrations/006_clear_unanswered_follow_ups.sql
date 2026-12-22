-- Automatic reminders used to flag applications no one had answered. Clear those,
-- matched by the reminder's own wording so follow-ups the user set are kept, and
-- give the reminders back in case a recruiter does get in touch.
UPDATE applications SET
    action      = '',
    action_note = '',
    action_due  = NULL,
    nudge_count = 0,
    nudged_at   = NULL
WHERE status = 'applied'
  AND action = 'follow_up'
  AND nudge_count > 0
  AND (action_note LIKE 'No reply in %+ days: send the recruiter a short follow-up'
    OR action_note LIKE 'No response in %+ days: check the candidate portal, %');
