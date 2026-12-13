// Package tracker follows the orders of the counter: the stations tell it which items they have made.
package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// saveTimeout is how long the tracker waits for the database.
const saveTimeout = 2 * time.Second

// OrderRepository records what happens to the items of the orders.
type OrderRepository interface {
	// MarkItemReady records that a line item is made. It fails if there is no such item.
	MarkItemReady(ctx context.Context, lineItemID uuid.UUID) error
}

// Tracker updates the orders when the stations report on their items.
type Tracker struct {
	orders OrderRepository
	log    logger.Logger
}

// New returns a Tracker that records what it learns in orders.
func New(orders OrderRepository, log logger.Logger) *Tracker {
	return &Tracker{orders: orders, log: log}
}

// DrinkReady handles a DrinkReady event: it marks the line item ready.
// It has the signature of rabbitmq.Handler, so it can be passed to rabbitmq.Consume.
func (t *Tracker) DrinkReady(ctx context.Context, body []byte) error {
	var e event.DrinkReady
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}

	if e.LineItemID == uuid.Nil {
		return errors.New("event has no line item ID")
	}

	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()

	if err := t.orders.MarkItemReady(ctx, e.LineItemID); err != nil {
		return err
	}

	t.log.Info("item ready", "order_id", e.OrderID, "line_item_id", e.LineItemID, "item", e.ItemType)

	return nil
}
