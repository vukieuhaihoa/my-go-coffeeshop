// Package store keeps the records of the kitchen in PostgreSQL, in the schema kitchen.
// No other service reads or writes that schema: they learn about foods only through events.
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

// ON CONFLICT DO NOTHING: if the line item has a row already, keep it and insert nothing.
const insertFood = `
INSERT INTO kitchen.foods (line_item_id, order_id, item_type, made_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (line_item_id) DO NOTHING`

// Foods is the record of the foods the kitchen has made, one row for each line item.
type Foods struct {
	db *sql.DB
}

// NewFoods returns a record of foods kept in db.
func NewFoods(db *sql.DB) *Foods {
	return &Foods{db: db}
}

// Save records that the food of a line item is made. If that line item has a record already,
// Save changes nothing and returns nil: a message that comes twice still leaves one row.
func (f *Foods) Save(ctx context.Context, food event.ItemReady) error {
	_, err := f.db.ExecContext(ctx, insertFood, food.LineItemID, food.OrderID, food.ItemType, food.ReadyAt)
	if err != nil {
		return fmt.Errorf("save food of line item %s: %w", food.LineItemID, err)
	}
	return nil
}
