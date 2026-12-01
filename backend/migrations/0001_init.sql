-- Smart Campaign Composer: initial schema.
-- Delivery guarantees live in constraints: UNIQUE(campaign_id, user_id, channel)
-- and a unique idempotency_key on messages (CLAUDE.md hard rule 5).

CREATE TYPE channel         AS ENUM ('sms', 'email');
CREATE TYPE campaign_status AS ENUM ('draft', 'approved', 'sending', 'completed', 'cancelled');
CREATE TYPE message_status  AS ENUM ('queued', 'sending', 'sent', 'failed', 'skipped');
CREATE TYPE consent_status  AS ENUM ('granted', 'revoked');
CREATE TYPE cart_event_type AS ENUM ('added', 'removed');

CREATE TABLE users (
    id          bigint PRIMARY KEY,
    first_name  text NOT NULL,
    last_name   text NOT NULL,
    email       text NOT NULL UNIQUE,
    phone       text UNIQUE,
    city        text NOT NULL,
    language    text NOT NULL DEFAULT 'tr',
    created_at  timestamptz NOT NULL
);

CREATE TABLE channel_consents (
    user_id     bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    channel     channel NOT NULL,
    status      consent_status NOT NULL,
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (user_id, channel)
);

CREATE TABLE orders (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    total      numeric(12,2) NOT NULL CHECK (total >= 0),
    placed_at  timestamptz NOT NULL
);
CREATE INDEX orders_user_placed_idx ON orders (user_id, placed_at);

CREATE TABLE cart_events (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    product_id   text NOT NULL,
    category     text NOT NULL,
    event_type   cart_event_type NOT NULL,
    occurred_at  timestamptz NOT NULL
);
CREATE INDEX cart_events_user_occurred_idx ON cart_events (user_id, occurred_at);

CREATE TABLE campaigns (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    brief         text NOT NULL,
    status        campaign_status NOT NULL DEFAULT 'draft',
    segment_rule  jsonb,
    segment_size  int,
    llm_model     text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    approved_at   timestamptz
);

CREATE TABLE campaign_contents (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    campaign_id  uuid NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    channel      channel NOT NULL,
    revision     int NOT NULL,
    subject      text,
    body         text NOT NULL,
    source       text NOT NULL CHECK (source IN ('llm', 'human_edit')),
    validation   jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (campaign_id, channel, revision)
);

CREATE TABLE llm_calls (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    campaign_id        uuid REFERENCES campaigns(id) ON DELETE SET NULL,
    kind               text NOT NULL CHECK (kind IN ('segment', 'content')),
    model              text NOT NULL,
    raw_response       jsonb,
    validation_errors  jsonb,
    repaired           boolean NOT NULL DEFAULT false,
    input_tokens       int,
    output_tokens      int,
    latency_ms         int,
    created_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE messages (
    id                  bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    campaign_id         uuid NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    user_id             bigint NOT NULL REFERENCES users(id),
    channel             channel NOT NULL,
    rendered_subject    text,
    rendered_body       text NOT NULL,
    status              message_status NOT NULL DEFAULT 'queued',
    attempts            int NOT NULL DEFAULT 0,
    next_attempt_at     timestamptz NOT NULL DEFAULT now(),
    locked_until        timestamptz,
    idempotency_key     text NOT NULL UNIQUE,
    provider_message_id text,
    last_error          text,
    created_at          timestamptz NOT NULL DEFAULT now(),
    sent_at             timestamptz,
    UNIQUE (campaign_id, user_id, channel)
);
-- Serves the dispatcher's "next due queued message per channel" scan.
CREATE INDEX messages_queued_idx ON messages (channel, next_attempt_at) WHERE status = 'queued';

CREATE TABLE message_attempts (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id   bigint NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    attempt_no   int NOT NULL,
    outcome      text NOT NULL,
    http_status  int,
    latency_ms   int,
    error        text,
    at           timestamptz NOT NULL DEFAULT now()
);
