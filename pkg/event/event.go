// Package event defines the messages the services send each other through RabbitMQ.
// It is the contract between publisher and consumer: change it on both sides at once.
package event

import (
	"time"

	"github.com/google/uuid"
)

// Routing keys of the messages published to the order exchange.
const (
	BaristaOrderKey = "orders.barista"
	KitchenOrderKey = "orders.kitchen"
	DrinkReadyKey   = "drinks.ready"
)

// Event is a message published to the order exchange.
type Event interface {
	// RoutingKey decides which queues get the event.
	RoutingKey() string
}

// BaristaOrdered asks a barista to make one drink of an order.
type BaristaOrdered struct {
	OrderID    uuid.UUID `json:"order_id"`
	LineItemID uuid.UUID `json:"line_item_id"`
	ItemType   string    `json:"item_type"`
	Location   string    `json:"location"`
	OrderedAt  time.Time `json:"ordered_at"`
}

// RoutingKey implements Event.
func (BaristaOrdered) RoutingKey() string { return BaristaOrderKey }

// KitchenOrdered asks a kitchen to make one food item of an order.
type KitchenOrdered struct {
	OrderID    uuid.UUID `json:"order_id"`
	LineItemID uuid.UUID `json:"line_item_id"`
	ItemType   string    `json:"item_type"`
	Location   string    `json:"location"`
	OrderedAt  time.Time `json:"ordered_at"`
}

// RoutingKey implements Event.
func (KitchenOrdered) RoutingKey() string { return KitchenOrderKey }

// DrinkReady tells the counter that a barista has made one drink of an order.
type DrinkReady struct {
	OrderID    uuid.UUID `json:"order_id"`
	LineItemID uuid.UUID `json:"line_item_id"`
	ItemType   string    `json:"item_type"`
	ReadyAt    time.Time `json:"ready_at"`
}

// RoutingKey implements Event.
func (DrinkReady) RoutingKey() string { return DrinkReadyKey }
