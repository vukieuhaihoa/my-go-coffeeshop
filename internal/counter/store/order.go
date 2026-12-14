// Package store keeps the orders of the counter in PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
)

var (
	// ErrOrderNotFound is returned by ByID when no order has the given ID.
	ErrOrderNotFound = errors.New("order not found")

	// ErrLineItemNotFound is returned by MarkItemReady when no line item has the given ID.
	ErrLineItemNotFound = errors.New("line item not found")
)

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
INSERT INTO counter.orders (id, order_source, location, loyalty_member_id, status, placed_at)
VALUES ($1, $2, $3, $4, $5, $6)`

	insertLineItem = `
INSERT INTO counter.line_items (id, order_id, item_type, price, station)
VALUES ($1, $2, $3, $4, $5)`

	selectOrder = `
SELECT order_source, location, loyalty_member_id, status, placed_at
FROM counter.orders
WHERE id = $1`

	selectLineItems = `
SELECT id, item_type, price, station, status
FROM counter.line_items
WHERE order_id = $1
ORDER BY id`

	updateItemStatus = `
UPDATE counter.line_items
SET status = $2
WHERE id = $1`
)

// Save stores a new order and its line items in one transaction: either all rows are written, or none.
func (r *Orders) Save(ctx context.Context, o *domain.Order) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	// After Commit, Rollback does nothing and returns sql.ErrTxDone.
	defer func() { _ = tx.Rollback() }()

	loyalty := sql.NullString{String: o.LoyaltyMemberID, Valid: o.LoyaltyMemberID != ""}
	if _, err := tx.ExecContext(ctx, insertOrder, o.ID, o.OrderSource, o.Location, loyalty, string(o.Status()), o.PlacedAt); err != nil {
		return fmt.Errorf("insert order %s: %w", o.ID, err)
	}

	for _, item := range o.LineItems() {
		if _, err := tx.ExecContext(ctx, insertLineItem, item.ID, o.ID, item.ItemType, item.Price, string(item.Station)); err != nil {
			return fmt.Errorf("insert line item %s: %w", item.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// ByID loads the order with the given ID. It returns an error wrapping ErrOrderNotFound if there is none.
func (r *Orders) ByID(ctx context.Context, id uuid.UUID) (*domain.Order, error) {
	var (
		source, location string
		loyalty          sql.NullString
		placedAt         time.Time
		status           domain.OrderStatus
	)
	err := r.db.QueryRowContext(ctx, selectOrder, id).Scan(&source, &location, &loyalty, &status, &placedAt)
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

	var items []domain.LineItem
	for rows.Next() {
		var item domain.LineItem
		if err := rows.Scan(&item.ID, &item.ItemType, &item.Price, &item.Station, &item.Status); err != nil {
			return nil, fmt.Errorf("scan line item of %s: %w", id, err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read line items of %s: %w", id, err)
	}

	return domain.RestoreOrder(id, source, location, loyalty.String, status, placedAt, items), nil
}

// MarkItemReady records that the line item with the given ID is made. It returns an error wrapping
// ErrLineItemNotFound if there is no such item. Marking an item that is ready already changes nothing,
// so an event that arrives twice does no harm.
func (r *Orders) MarkItemReady(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, updateItemStatus, id, string(domain.ItemReady))
	if err != nil {
		return fmt.Errorf("mark line item %s ready: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark line item %s ready: %w", id, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: %s", ErrLineItemNotFound, id)
	}
	return nil
}
