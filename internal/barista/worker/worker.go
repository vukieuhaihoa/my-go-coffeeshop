// Package worker makes the drinks that the counter asks for.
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

// retryDelay is how long the barista waits before trying again to tell the counter a drink is ready.
const retryDelay = 500 * time.Millisecond

// Publisher sends a message to the order exchange with the given routing key.
type Publisher interface {
	Publish(ctx context.Context, routingKey string, body []byte) error
}

// Barista makes drinks one at a time.
type Barista struct {
	log        logger.Logger
	brewTime   time.Duration
	pub        Publisher
	retryDelay time.Duration
}

// New creates a new Barista instance with the provided logger and brew time.
// Parameters:
//   - log: The logger to be used for logging within the Barista.
//   - brewTime: The duration it takes to brew a drink.
//   - pub: The publisher to be used for publishing messages.
//
// Returns:
//   - A pointer to a Barista instance.
func New(log logger.Logger, brewTime time.Duration, pub Publisher) *Barista {
	return &Barista{
		log:        log,
		brewTime:   brewTime,
		pub:        pub,
		retryDelay: retryDelay,
	}
}

// Handle makes the one drink that a BaristaOrdered event asks for.
// It stops brewing as soon as ctx is done.
// Parameters:
//   - ctx: Done when the barista must stop, for example at shutdown.
//   - body: The raw message body containing the event.
//
// Returns:
//   - An error if the event cannot be decoded or does not say what to make,
//     or an error wrapping ctx.Err() if the barista had to stop before the drink was ready.
func (b *Barista) Handle(ctx context.Context, body []byte) error {
	var e event.BaristaOrdered
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}

	if e.OrderID == uuid.Nil || e.LineItemID == uuid.Nil || e.ItemType == "" {
		return errors.New("event has no order ID or line item ID or item type")
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("stop brewing %s: %w", e.ItemType, ctx.Err())
	case <-time.After(b.brewTime):
	}

	b.log.Info("drink ready", "order_id", e.OrderID, "item", e.ItemType, "location", e.Location)

	ready, err := json.Marshal(event.DrinkReady{
		OrderID:    e.OrderID,
		LineItemID: e.LineItemID,
		ItemType:   e.ItemType,
		ReadyAt:    time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("marshal drink ready event: %w", err)
	}

	return b.send(ctx, event.DrinkReadyKey, ready)
}

// send publishes body, and tries again every retryDelay until it works or ctx is done.
// The drink is made: giving up would leave the counter waiting for it forever.
func (b *Barista) send(ctx context.Context, routingKey string, body []byte) error {
	for {
		err := b.pub.Publish(ctx, routingKey, body)
		if err == nil {
			return nil
		}

		b.log.Warn("cannot tell the counter yet", "retry_in", b.retryDelay, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("stop sending drink ready: %w", ctx.Err())
		case <-time.After(b.retryDelay):
		}
	}
}
