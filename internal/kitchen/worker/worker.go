// Package worker makes the foods that the counter asks for.
package worker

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

// retryDelay is how long the kitchen waits before trying again to record a food or to tell the counter.
const retryDelay = 500 * time.Millisecond

// Publisher sends a message to the order exchange with the given routing key.
type Publisher interface {
	Publish(ctx context.Context, routingKey string, body []byte) error
}

// Foods keeps a record of the foods the kitchen has made.
type Foods interface {
	// Save records that a food is made. Saving the same line item twice keeps one record.
	Save(ctx context.Context, food event.ItemReady) error
}

// Kitchen makes foods one at a time.
type Kitchen struct {
	log        logger.Logger
	cookTime   time.Duration
	pub        Publisher
	foods      Foods
	retryDelay time.Duration
}

// New creates a new Kitchen instance with the provided logger and cook time.
// Parameters:
//   - log: The logger to be used for logging within the Kitchen.
//   - cookTime: The duration it takes to cook a food.
//   - pub: The publisher to be used for publishing messages.
//   - foods: The record of the foods made.
//
// Returns:
//   - A pointer to a Kitchen instance.
func New(log logger.Logger, cookTime time.Duration, pub Publisher, d Foods) *Kitchen {
	return &Kitchen{
		log:        log,
		cookTime:   cookTime,
		pub:        pub,
		foods:      d,
		retryDelay: retryDelay,
	}
}

// Handle makes the one food that a KitchenOrdered event asks for.
// It stops cooking as soon as ctx is done.
// Parameters:
//   - ctx: Done when the kitchen must stop, for example at shutdown.
//   - body: The raw message body containing the event.
//
// Returns:
//   - An error if the event cannot be decoded or does not say what to make,
//     or an error wrapping ctx.Err() if the kitchen had to stop before the food was ready.
func (k *Kitchen) Handle(ctx context.Context, body []byte) error {
	var e event.KitchenOrdered
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}

	if e.OrderID == uuid.Nil || e.LineItemID == uuid.Nil || e.ItemType == "" {
		return errors.New("event has no order ID or line item ID or item type")
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("stop cooking %s: %w", e.ItemType, ctx.Err())
	case <-time.After(k.cookTime):
	}

	k.log.Info("food ready", "order_id", e.OrderID, "item", e.ItemType, "location", e.Location)

	ready := event.FoodReady{
		OrderID:    e.OrderID,
		LineItemID: e.LineItemID,
		ItemType:   e.ItemType,
		ReadyAt:    time.Now().UTC(),
	}
	msg, err := json.Marshal(ready)
	if err != nil {
		return fmt.Errorf("marshal food ready event: %w", err)
	}

	// The food is made: from here on, giving up would leave the counter waiting for it forever.
	err = k.retry(ctx, "record the food", func() error {
		return k.foods.Save(ctx, event.ItemReady(ready))
	})
	if err != nil {
		return err
	}
	return k.retry(ctx, "tell the counter", func() error {
		return k.pub.Publish(ctx, event.FoodReadyKey, msg)
	})
}

// retry calls try until it works or ctx is done, waiting retryDelay between tries.
// what says what try does, for the log and the error.
func (k *Kitchen) retry(ctx context.Context, what string, try func() error) error {
	for {
		err := try()
		if err == nil {
			return nil
		}

		k.log.Warn("cannot "+what+" yet", "retry_in", k.retryDelay, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("stop trying to %s: %w", what, ctx.Err())
		case <-time.After(k.retryDelay):
		}
	}
}
