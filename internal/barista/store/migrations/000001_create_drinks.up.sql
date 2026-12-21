-- The barista's own schema: no other service reads or writes it (database per service).
CREATE SCHEMA IF NOT EXISTS barista;

-- One row for each drink the barista has made.
-- The key is the ID of the line item at the counter: a message that comes twice still makes one row.
CREATE TABLE IF NOT EXISTS barista.drinks (
    line_item_id uuid        PRIMARY KEY,
    order_id     uuid        NOT NULL,
    item_type    text        NOT NULL,
    made_at      timestamptz NOT NULL
);
