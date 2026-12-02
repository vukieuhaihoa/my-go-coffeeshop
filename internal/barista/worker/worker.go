// Package worker makes the drinks that the counter asks for.
package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// Barista makes drinks one at a time.
type Barista struct {
	log      logger.Logger
	brewTime time.Duration
}

// New creates a new Barista instance with the provided logger and brew time.
// Parameters:
//   - log: The logger to be used for logging within the Barista.
//   - brewTime: The duration it takes to brew a drink.
//
// Returns:
//   - A pointer to a Barista instance.
func New(log logger.Logger, brewTime time.Duration) *Barista {
	return &Barista{
		log:      log,
		brewTime: brewTime,
	}
}

// Handle makes the one drink that a BaristaOrdered event asks for.
// Parameters:
//   - body: The raw message body containing the event.
//
// Returns:
//   - An error if the event cannot be decoded or does not say what to make.
func (b *Barista) Handle(body []byte) error {
	var e event.BaristaOrdered
	if err := json.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("decode event: %w", err)
	}

	if e.OrderID == uuid.Nil || e.ItemType == "" {
		return errors.New("event has no order ID or item type")
	}

	time.Sleep(b.brewTime)
	b.log.Info("drink ready", "order_id", e.OrderID, "item", e.ItemType, "location", e.Location)
	return nil
}
