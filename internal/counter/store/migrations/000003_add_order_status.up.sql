-- An order is placed until every item is ready; then it is fulfilled.
ALTER TABLE counter.orders
    ADD COLUMN status text NOT NULL DEFAULT 'placed' CHECK (status IN ('placed', 'fulfilled'));

-- Orders whose items were all made before this migration are fulfilled already.
UPDATE counter.orders o
SET status = 'fulfilled'
WHERE NOT EXISTS (
    SELECT 1
    FROM counter.line_items l
    WHERE l.order_id = o.id
      AND l.status <> 'ready'
);
