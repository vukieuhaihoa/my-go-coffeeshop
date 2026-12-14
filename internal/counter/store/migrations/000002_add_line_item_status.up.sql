-- Every item starts pending. The counter marks it ready when the barista says the drink is made.
-- Rows that exist already get the default: their items were ordered before anyone tracked them.
ALTER TABLE counter.line_items
    ADD COLUMN status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ready'));
