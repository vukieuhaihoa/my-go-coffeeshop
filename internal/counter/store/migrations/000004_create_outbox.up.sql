-- Events waiting to be published. Save writes them in the same transaction as their order,
-- and the relay publishes them, then sets sent_at.
CREATE TABLE counter.outbox (
    id          uuid        PRIMARY KEY,           -- UUID v7, sent as the MessageId of the message
    exchange    text        NOT NULL CHECK (exchange <> ''),  -- only the relay of this exchange sends the row
    routing_key text        NOT NULL,
    body        jsonb       NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz                        -- NULL: not sent yet
);

-- The relay only looks for rows not sent yet. This index holds only those, so it stays small.
CREATE INDEX outbox_unsent_idx ON counter.outbox (exchange, id) WHERE sent_at IS NULL;
