-- The repeat notice (ADR-0013) asks "which messages does this person already
-- have on this channel?" for every recipient of a draft. The unique index leads
-- with campaign_id, so that lookup walked all of it: about 1.5 s at 200,000
-- messages, 12 ms with this index (measured on the e2e stack).
CREATE INDEX messages_user_channel_idx ON messages (user_id, channel);
