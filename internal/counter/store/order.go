// Package store keeps the orders of the counter in PostgreSQL.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
)

// ErrOrderNotFound is returned by ByID when no order has the given ID.
var ErrOrderNotFound = errors.New("order not found")

// Orders is the repository of orders: it saves and loads a whole order, line items included.
type Orders struct {
	db       *sql.DB
	exchange string // the exchange to put the events in the outbox for
}

// NewOrders returns a repository that keeps orders in db.
func NewOrders(db *sql.DB, exchange string) *Orders {
	return &Orders{db: db, exchange: exchange}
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

	// FOR UPDATE locks the row until the transaction ends: another FOR UPDATE of the same row waits.
	selectOrderForUpdate = selectOrder + `
FOR UPDATE`

	selectLineItems = `
SELECT id, item_type, price, station, status
FROM counter.line_items
WHERE order_id = $1
ORDER BY id`

	updateOrderStatus = `
UPDATE counter.orders
SET status = $2
WHERE id = $1`

	updateItemStatus = `
UPDATE counter.line_items
SET status = $2
WHERE id = $1`

	// The LIMIT is inside WITH, on the orders: a LIMIT on the joined rows would cut an order in two.
	selectRecent = `
WITH recent AS (
    SELECT id, order_source, location, loyalty_member_id, status, placed_at
    FROM counter.orders
    ORDER BY placed_at DESC, id DESC
    LIMIT $1
)
SELECT o.id, o.order_source, o.location, o.loyalty_member_id, o.status, o.placed_at,
       l.id, l.item_type, l.price, l.station, l.status
FROM recent o
JOIN counter.line_items l ON l.order_id = o.id
ORDER BY o.placed_at DESC, o.id DESC, l.id`

	insertOutbox = `
INSERT INTO counter.outbox (id, exchange, routing_key, body)
VALUES ($1, $2, $3, $4)`
)

// querier is what *sql.DB and *sql.Tx have in common, so that the same code reads in a transaction or not.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Save stores a new order, its line items and its events in one transaction: either all rows are written,
// or none. The events wait in the outbox until the relay sends them: an order is never saved without them.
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

	for _, e := range o.Events() {
		body, err := json.Marshal(e)
		if err != nil {
			return fmt.Errorf("encode event of order %s: %w", o.ID, err)
		}
		// The ID is made once, here. The relay sends it as the MessageId each time it sends this event.
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.ExecContext(ctx, insertOutbox, id, r.exchange, e.RoutingKey(), body); err != nil {
			return fmt.Errorf("insert event of order %s: %w", o.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

// ByID loads the order with the given ID. It returns an error wrapping ErrOrderNotFound if there is none.
func (r *Orders) ByID(ctx context.Context, id uuid.UUID) (*domain.Order, error) {
	return loadOrder(ctx, r.db, selectOrder, id)
}

// loadOrder reads one order and its line items with q, a database or a transaction.
// query selects the order row: selectOrder, or selectOrderForUpdate to lock it.
func loadOrder(ctx context.Context, q querier, query string, id uuid.UUID) (*domain.Order, error) {
	var (
		source, location string
		loyalty          sql.NullString
		placedAt         time.Time
		status           domain.OrderStatus
	)
	err := q.QueryRowContext(ctx, query, id).Scan(&source, &location, &loyalty, &status, &placedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrOrderNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("select order %s: %w", id, err)
	}

	rows, err := q.QueryContext(ctx, selectLineItems, id)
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

// Update changes the order with the given ID in one transaction: it loads the order, calls change,
// and saves the status of the order and of each item. If change returns an error, nothing is saved.
//
// The order row stays locked until the transaction ends. A second Update of the same order waits,
// then loads the order with the changes of the first. So keep change quick, and never call another
// service from it: everyone else who wants this order waits meanwhile.
// It returns an error wrapping ErrOrderNotFound if there is no such order.
func (r *Orders) Update(ctx context.Context, id uuid.UUID, change func(*domain.Order) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	// After Commit, Rollback does nothing and returns sql.ErrTxDone.
	defer func() { _ = tx.Rollback() }()

	o, err := loadOrder(ctx, tx, selectOrderForUpdate, id)
	if err != nil {
		return err
	}

	if err = change(o); err != nil {
		return err
	}

	if _, err = tx.ExecContext(ctx, updateOrderStatus, o.ID, string(o.Status())); err != nil {
		return fmt.Errorf("update order %s: %w", o.ID, err)
	}

	for _, item := range o.LineItems() {
		if _, err = tx.ExecContext(ctx, updateItemStatus, item.ID, string(item.Status)); err != nil {
			return fmt.Errorf("update line item %s: %w", item.ID, err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// orderHead is the part of a row of selectRecent that belongs to the order, not to the line item.
type orderHead struct {
	id               uuid.UUID
	source, location string
	loyalty          sql.NullString
	status           domain.OrderStatus
	placedAt         time.Time
}

// Recent returns the latest orders, the newest first, at most limit of them, each with all its line items.
// It only reads: it takes no lock, so it never waits for an Update.
func (r *Orders) Recent(ctx context.Context, limit int) ([]*domain.Order, error) {
	rows, err := r.db.QueryContext(ctx, selectRecent, limit)
	if err != nil {
		return nil, fmt.Errorf("select recent orders: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var heads []orderHead
	items := make(map[uuid.UUID][]domain.LineItem)
	for rows.Next() {
		var (
			h    orderHead
			item domain.LineItem
		)

		if err := rows.Scan(&h.id, &h.source, &h.location, &h.loyalty, &h.status, &h.placedAt,
			&item.ID, &item.ItemType, &item.Price, &item.Station, &item.Status); err != nil {
			return nil, fmt.Errorf("scan recent order: %w", err)
		}
		if len(heads) == 0 || heads[len(heads)-1].id != h.id {
			heads = append(heads, h)
		}
		items[h.id] = append(items[h.id], item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read recent orders: %w", err)
	}

	return lo.Map(heads, func(h orderHead, _ int) *domain.Order {
		return domain.RestoreOrder(h.id, h.source, h.location, h.loyalty.String, h.status, h.placedAt, items[h.id])
	}), nil
}
