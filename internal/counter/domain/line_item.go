package domain

import "github.com/google/uuid"

// ItemStatus says whether the station has made the item yet.
type ItemStatus string

// The statuses of a line item.
const (
	ItemPending ItemStatus = "pending"
	ItemReady   ItemStatus = "ready"
)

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
	Status   ItemStatus
}
