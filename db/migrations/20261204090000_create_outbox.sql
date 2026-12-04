-- Platform messaging tables (ARCHITECTURE.md → Outbox): the transactional outbox the relay publishes
-- from, and the record of messages each consumer has handled (idempotency).

-- +goose Up
-- One row per message to publish. Services insert it in the same transaction as their data;
-- the worker's relay publishes it to RabbitMQ and sets published_at.
CREATE TABLE outbox (
  id           uuid        PRIMARY KEY,               -- = message id (AMQP message_id)
  exchange     text        NOT NULL CHECK (exchange IN ('proptech.events', 'proptech.jobs', 'proptech.delayed')),
  routing_key  text        NOT NULL,                  -- message type, e.g. viewing.requested
  payload      jsonb       NOT NULL,                  -- the JSON body: id, type, occurredAt, data
  headers      jsonb       NOT NULL DEFAULT '{}',     -- x-request-id
  delay_ms     bigint      CHECK (delay_ms > 0),      -- proptech.delayed only
  created_at   timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz,                           -- NULL = not sent yet
  attempts     int         NOT NULL DEFAULT 0,        -- failed publish attempts
  last_error   text,
  CHECK ((exchange = 'proptech.delayed') = (delay_ms IS NOT NULL))
);
-- The relay's queue: only unsent rows, oldest first.
CREATE INDEX outbox_unpublished ON outbox (created_at, id) WHERE published_at IS NULL;
-- The cleanup job deletes sent rows by age.
CREATE INDEX outbox_published_at ON outbox (published_at) WHERE published_at IS NOT NULL;

COMMENT ON TABLE outbox IS 'Transactional outbox: messages written with the data, published to RabbitMQ by the worker relay';
COMMENT ON COLUMN outbox.published_at IS 'When RabbitMQ confirmed the message; NULL = waiting for the relay';

-- Append-only: one row per (consumer, message) a consumer has handled, written in the handler's
-- transaction, so a redelivered message is acked and skipped.
CREATE TABLE processed_messages (
  consumer     text        NOT NULL,                  -- queue name, e.g. notification.events
  message_id   uuid        NOT NULL,
  processed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (consumer, message_id)
);
-- The cleanup job deletes old rows by age.
CREATE INDEX processed_messages_processed_at ON processed_messages (processed_at);

COMMENT ON TABLE processed_messages IS 'Idempotent consumers: messages already handled, per consumer queue';

-- +goose Down
DROP TABLE IF EXISTS processed_messages;
DROP TABLE IF EXISTS outbox;
