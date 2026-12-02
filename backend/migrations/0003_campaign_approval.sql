-- Phase 5: keep what the marketer was shown apart from what was approved.
-- segment_size is the size the campaign currently acts on (shown at
-- generation, approved total after approval); shown_* never change.
ALTER TABLE campaigns
    ADD COLUMN shown_size          int,
    ADD COLUMN shown_sms           int,
    ADD COLUMN shown_email         int,
    ADD COLUMN approved_sms        int,
    ADD COLUMN approved_email      int,
    ADD COLUMN skipped_over_limit  int NOT NULL DEFAULT 0;
