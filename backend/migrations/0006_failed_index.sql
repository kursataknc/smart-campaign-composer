-- The failed view pages a campaign's failed messages by id. A partial index
-- keeps that read proportional to the failures, not to the audience.
CREATE INDEX messages_failed_idx ON messages (campaign_id, id) WHERE status = 'failed';
