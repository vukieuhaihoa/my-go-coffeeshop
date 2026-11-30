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
)

// OrderPlaced tells one station (barista or kitchen) which items of a new order it has to make.
type OrderPlaced struct {
	OrderSource     string    `json:"order_source"`
	Location        string    `json:"location"`
	LoyaltyMemberID string    `json:"loyalty_member_id,omitempty"`
	Items           []string  `json:"items"`
	PlacedAt        time.Time `json:"placed_at"`
}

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
