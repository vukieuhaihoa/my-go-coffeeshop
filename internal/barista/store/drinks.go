// Package store keeps the records of the barista in PostgreSQL, in the schema barista.
// No other service reads or writes that schema: they learn about drinks only through events.
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

// ON CONFLICT DO NOTHING: if the line item has a row already, keep it and insert nothing.
const insertDrink = `
INSERT INTO barista.drinks (line_item_id, order_id, item_type, made_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (line_item_id) DO NOTHING`

// Drinks is the record of the drinks the barista has made, one row for each line item.
type Drinks struct {
	db *sql.DB
}

// NewDrinks returns a record of drinks kept in db.
func NewDrinks(db *sql.DB) *Drinks {
	return &Drinks{db: db}
}

// Save records that the drink of a line item is made. If that line item has a record already,
// Save changes nothing and returns nil: a message that comes twice still leaves one row.
func (d *Drinks) Save(ctx context.Context, drink event.ItemReady) error {
	_, err := d.db.ExecContext(ctx, insertDrink, drink.LineItemID, drink.OrderID, drink.ItemType, drink.ReadyAt)
	if err != nil {
		return fmt.Errorf("save drink of line item %s: %w", drink.LineItemID, err)
	}
	return nil
}
