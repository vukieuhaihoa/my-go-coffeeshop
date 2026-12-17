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

// retryDelay is how long the barista waits before trying again to record a drink or to tell the counter.
const retryDelay = 500 * time.Millisecond

// Publisher sends a message to the order exchange with the given routing key.
type Publisher interface {
	Publish(ctx context.Context, routingKey string, body []byte) error
}

// Drinks keeps a record of the drinks the barista has made.
type Drinks interface {
	// Save records that a drink is made. Saving the same line item twice keeps one record.
	Save(ctx context.Context, drink event.ItemReady) error
}

// Barista makes drinks one at a time.
type Barista struct {
	log        logger.Logger
	brewTime   time.Duration
	pub        Publisher
	drinks     Drinks
	retryDelay time.Duration
}

// New creates a new Barista instance with the provided logger and brew time.
// Parameters:
//   - log: The logger to be used for logging within the Barista.
//   - brewTime: The duration it takes to brew a drink.
//   - pub: The publisher to be used for publishing messages.
//   - drinks: The record of the drinks made.
//
// Returns:
//   - A pointer to a Barista instance.
func New(log logger.Logger, brewTime time.Duration, pub Publisher, d Drinks) *Barista {
	return &Barista{
		log:        log,
		brewTime:   brewTime,
		pub:        pub,
		drinks:     d,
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

	ready := event.DrinkReady{
		OrderID:    e.OrderID,
		LineItemID: e.LineItemID,
		ItemType:   e.ItemType,
		ReadyAt:    time.Now().UTC(),
	}
	msg, err := json.Marshal(ready)
	if err != nil {
		return fmt.Errorf("marshal drink ready event: %w", err)
	}

	// The drink is made: from here on, giving up would leave the counter waiting for it forever.
	err = b.retry(ctx, "record the drink", func() error {
		return b.drinks.Save(ctx, event.ItemReady(ready))
	})
	if err != nil {
		return err
	}
	return b.retry(ctx, "tell the counter", func() error {
		return b.pub.Publish(ctx, event.DrinkReadyKey, msg)
	})
}

// retry calls try until it works or ctx is done, waiting retryDelay between tries.
// what says what try does, for the log and the error.
func (b *Barista) retry(ctx context.Context, what string, try func() error) error {
	for {
		err := try()
		if err == nil {
			return nil
		}

		b.log.Warn("cannot "+what+" yet", "retry_in", b.retryDelay, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("stop trying to %s: %w", what, ctx.Err())
		case <-time.After(b.retryDelay):
		}
	}
}
