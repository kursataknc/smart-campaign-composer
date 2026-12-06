-- Phase 12b: how many manual resend rounds a campaign has had. A resend must
-- name the round its sender saw (a stale tab is refused) and the round count is
-- capped (ADR-0011 update). Campaigns resent before this column existed start at
-- 0: their earlier rounds were never counted and cannot be reconstructed.
ALTER TABLE campaigns ADD COLUMN retry_rounds int NOT NULL DEFAULT 0 CHECK (retry_rounds >= 0);
