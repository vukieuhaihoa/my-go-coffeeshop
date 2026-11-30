// Package event defines the messages the services send each other through RabbitMQ.
// It is the contract between publisher and consumer: change it on both sides at once.
package event

import "time"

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
