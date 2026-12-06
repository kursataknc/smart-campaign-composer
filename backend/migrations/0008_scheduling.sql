-- Phase 13: scheduled sending (ADR-0012). send_at is when the marketer asked
-- the campaign to start (null: send at approval); the queued messages already
-- carry it in next_attempt_at. cancelled_at is set by Cancel.
ALTER TABLE campaigns
    ADD COLUMN send_at      timestamptz,
    ADD COLUMN cancelled_at timestamptz,
    ADD CONSTRAINT campaigns_cancelled_at_ck CHECK ((cancelled_at IS NOT NULL) = (status = 'cancelled'));
