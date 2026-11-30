-- Keep each notification's observed rates immutable through later edits/retries.
-- Existing queued messages have no historical rate details and remain deliverable.
SET LOCAL lock_timeout = '5s';
ALTER TABLE monitor_email_outbox ADD COLUMN price_change JSONB;
