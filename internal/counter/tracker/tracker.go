// Package tracker follows the orders of the counter: the stations tell it which items they have made.
package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// saveTimeout is how long the tracker waits for the database.
const saveTimeout = 2 * time.Second

// OrderRepository changes the orders of the counter.
type OrderRepository interface {
	// Update loads the order with the given ID, calls change, and saves what change did, all at once.
	// While change runs, no one else changes the same order.
	Update(ctx context.Context, id uuid.UUID, change func(*domain.Order) error) error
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

// ItemReady handles a DrinkReady or a FoodReady event, read as the event.ItemReady they are both made from.
// It marks the line item ready, and the order fulfilled if that was its last item.
// It has the signature of rabbitmq.Handler, so it can be passed to rabbitmq.Consume.
func (t *Tracker) ItemReady(ctx context.Context, body []byte) error {
	var e event.ItemReady
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}

	if e.OrderID == uuid.Nil {
		return errors.New("event has no order ID")
	}

	if e.LineItemID == uuid.Nil {
		return errors.New("event has no line item ID")
	}

	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()

	var fulfilled bool
	err := t.orders.Update(ctx, e.OrderID, func(o *domain.Order) error {
		before := o.Status()
		if err := o.MarkItemReady(e.LineItemID); err != nil {
			return err
		}

		fulfilled = before != domain.OrderFulfilled && o.Status() == domain.OrderFulfilled
		return nil
	})
	if err != nil {
		return fmt.Errorf("update order %s: %w", e.OrderID, err)
	}

	t.log.Info("line item ready", "order_id", e.OrderID, "line_item_id", e.LineItemID, "item_type", e.ItemType, "ready_at", e.ReadyAt)

	if fulfilled {
		t.log.Info("order fulfilled", "order_id", e.OrderID)
	}

	return nil
}
