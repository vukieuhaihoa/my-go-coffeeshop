-- IF NOT EXISTS: a database set up with `make db-schema` before day 10 already has these tables.
CREATE SCHEMA IF NOT EXISTS counter;

CREATE TABLE IF NOT EXISTS counter.orders (
    id                uuid        PRIMARY KEY,
    order_source      text        NOT NULL,
    location          text        NOT NULL,
    loyalty_member_id text,                  -- NULL: khách không có thẻ thành viên
    placed_at         timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS counter.line_items (
    id        uuid          PRIMARY KEY,
    order_id  uuid          NOT NULL REFERENCES counter.orders (id) ON DELETE CASCADE,
    item_type text          NOT NULL,
    price     numeric(10,2) NOT NULL CHECK (price > 0),
    station   text          NOT NULL CHECK (station IN ('barista', 'kitchen'))
);

CREATE INDEX IF NOT EXISTS line_items_order_id_idx ON counter.line_items (order_id);
