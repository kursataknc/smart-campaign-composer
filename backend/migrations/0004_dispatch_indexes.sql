-- Phase 6: the lease reaper scans sending rows by locked_until. The existing
-- partial index (messages_queued_idx) only covers status = 'queued'.
CREATE INDEX messages_sending_idx ON messages (locked_until) WHERE status = 'sending';
