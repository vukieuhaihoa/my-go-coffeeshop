// Package store keeps the orders of the counter in PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/entity"
)

// ErrOrderNotFound is returned by ByID when no order has the given ID.
var ErrOrderNotFound = errors.New("order not found")

// Orders is the repository of orders: it saves and loads a whole order, line items included.
type Orders struct {
	db *sql.DB
}

// NewOrders returns a repository that keeps orders in db.
func NewOrders(db *sql.DB) *Orders {
	return &Orders{db: db}
}

const (
	insertOrder = `
INSERT INTO counter.orders (id, order_source, location, loyalty_member_id, placed_at)
VALUES ($1, $2, $3, $4, $5)`

	insertLineItem = `
INSERT INTO counter.line_items (id, order_id, item_type, price, station)
VALUES ($1, $2, $3, $4, $5)`

	selectOrder = `
SELECT order_source, location, loyalty_member_id, placed_at
FROM counter.orders
WHERE id = $1`

	selectLineItems = `
SELECT id, item_type, price, station
FROM counter.line_items
WHERE order_id = $1
ORDER BY id`
)

// Save stores a new order and its line items in one transaction: either all rows are written, or none.
func (r *Orders) Save(ctx context.Context, o *entity.Order) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	// After Commit, Rollback does nothing and returns sql.ErrTxDone.
	defer func() { _ = tx.Rollback() }()

	loyalty := sql.NullString{String: o.LoyaltyMemberID, Valid: o.LoyaltyMemberID != ""}
	if _, err := tx.ExecContext(ctx, insertOrder, o.ID, o.OrderSource, o.Location, loyalty, o.PlacedAt); err != nil {
		return fmt.Errorf("insert order %s: %w", o.ID, err)
	}

	for _, item := range o.LineItems() {
		if _, err := tx.ExecContext(ctx, insertLineItem, item.ID, o.ID, item.ItemType, item.Price, string(item.Station)); err != nil {
			return fmt.Errorf("insert line item %s: %w", item.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit : %w", err)
	}

	return nil
}

// ByID loads the order with the given ID. It returns an error wrapping ErrOrderNotFound if there is none.
func (r *Orders) ByID(ctx context.Context, id uuid.UUID) (*entity.Order, error) {
	var (
		source, location string
		loyalty          sql.NullString
		placedAt         time.Time
	)
	err := r.db.QueryRowContext(ctx, selectOrder, id).Scan(&source, &location, &loyalty, &placedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrOrderNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("select order %s: %w", id, err)
	}

	rows, err := r.db.QueryContext(ctx, selectLineItems, id)
	if err != nil {
		return nil, fmt.Errorf("select line items of order %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	var items []entity.LineItem
	for rows.Next() {
		var item entity.LineItem
		if err := rows.Scan(&item.ID, &item.ItemType, &item.Price, &item.Station); err != nil {
			return nil, fmt.Errorf("scan line item of %s: %w", id, err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read line items of %s: %w", id, err)
	}

	return entity.RestoreOrder(id, source, location, loyalty.String, placedAt, items), nil
}
