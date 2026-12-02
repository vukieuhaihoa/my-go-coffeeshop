package entity

import "github.com/google/uuid"

// Station is the part of the shop that makes an item.
type Station string

// The stations of the shop.
const (
	Barista Station = "barista"
	Kitchen Station = "kitchen"
)

// LineItem is one item of an order.
type LineItem struct {
	ID       uuid.UUID
	ItemType string
	Price    float64
	Station  Station
}
