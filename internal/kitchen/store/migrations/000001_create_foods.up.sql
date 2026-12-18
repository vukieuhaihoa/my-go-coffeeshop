-- The kitchen's own schema: no other service reads or writes it (database per service).
CREATE SCHEMA IF NOT EXISTS kitchen;

-- One row for each food the kitchen has made.
-- The key is the ID of the line item at the counter: a message that comes twice still makes one row.
CREATE TABLE IF NOT EXISTS kitchen.foods (
    line_item_id uuid        PRIMARY KEY,
    order_id     uuid        NOT NULL,
    item_type    text        NOT NULL,
    made_at      timestamptz NOT NULL
);
