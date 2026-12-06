-- Phase 12: manual retry of failed messages. attempts stays monotonic (it
-- fences Record); attempt_base marks where the current retry round started, so
-- each round has its own MAX_ATTEMPTS.
ALTER TABLE messages ADD COLUMN attempt_base int NOT NULL DEFAULT 0;
-- The failed view reads each message's latest attempt.
CREATE INDEX message_attempts_message_idx ON message_attempts (message_id, id);
-- The campaign list pages newest first.
CREATE INDEX campaigns_created_idx ON campaigns (created_at DESC, id DESC);
