// Package worker makes the drinks of an order.
package worker

import (
	"encoding/json"
	"fmt"
	"time"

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

// Handle processes an order.
// Parameters:
//   - body: The raw message body containing the order.
//
// Returns:
//   - An error if the order cannot be processed.
func (b *Barista) Handle(body []byte) error {
	var o event.OrderPlaced
	if err := json.Unmarshal(body, &o); err != nil {
		return fmt.Errorf("decode order: %w", err)
	}

	if len(o.Items) == 0 {
		return fmt.Errorf("order has no items")
	}

	for _, item := range o.Items {
		time.Sleep(b.brewTime)
		b.log.Info("drink ready", "item", item, "location", o.Location)
	}
	return nil
}
