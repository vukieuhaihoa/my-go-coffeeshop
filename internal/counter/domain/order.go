// Package domain holds the business objects of the counter: an order and its line items.
package domain

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

// OrderStatus says how far an order has got.
type OrderStatus string

// The statuses of an order.
const (
	// OrderPlaced means some items of the order are not made yet.
	OrderPlaced OrderStatus = "placed"
	// OrderFulfilled means every item of the order is made.
	OrderFulfilled OrderStatus = "fulfilled"
)

// Order is what a customer asked for at one location.
// It is the aggregate root of its line items: they are added only through AddLineItem,
// which checks each item and records the event that tells a station to make it.
type Order struct {
	ID              uuid.UUID
	OrderSource     string
	Location        string
	LoyaltyMemberID string
	PlacedAt        time.Time

	status    OrderStatus
	lineItems []LineItem
	events    []event.Event
}

// NewOrder returns an empty order with a new ID. Its status is OrderPlaced.
func NewOrder(orderSource, location, loyaltyMemberID string) *Order {
	return &Order{
		ID:              newID(),
		OrderSource:     orderSource,
		Location:        location,
		LoyaltyMemberID: loyaltyMemberID,
		// PostgreSQL keeps microseconds. Dropping the rest now means a saved order reads back equal.
		PlacedAt: time.Now().UTC().Truncate(time.Microsecond),

		status: OrderPlaced,
	}
}

// RestoreOrder rebuilds an order that was saved before, from what a repository read back.
// It keeps the IDs it is given and records no events: nothing new happened to the order.
// Only repositories should call it; everyone else creates orders with NewOrder.
func RestoreOrder(
	id uuid.UUID, orderSource, location, loyaltyMemberID string,
	status OrderStatus, placedAt time.Time, items []LineItem,
) *Order {
	return &Order{
		ID:              id,
		OrderSource:     orderSource,
		Location:        location,
		LoyaltyMemberID: loyaltyMemberID,
		PlacedAt:        placedAt,

		status:    status,
		lineItems: slices.Clone(items),
	}
}

// Status returns the status of the order.
func (o *Order) Status() OrderStatus {
	return o.status
}

// AddLineItem adds one item to the order and records the event for the station that makes it.
func (o *Order) AddLineItem(itemType string, price float64, station Station) error {
	if itemType == "" {
		return errors.New("item type is required")
	}
	if price <= 0 {
		return fmt.Errorf("%s: price must be positive, got %v", itemType, price)
	}

	item := LineItem{
		ID:       newID(),
		ItemType: itemType,
		Price:    price,
		Station:  station,
		Status:   ItemPending,
	}

	switch station {
	case Barista:
		o.events = append(o.events, event.BaristaOrdered{
			OrderID:    o.ID,
			LineItemID: item.ID,
			ItemType:   item.ItemType,
			Location:   o.Location,
			OrderedAt:  o.PlacedAt,
		})
	case Kitchen:
		o.events = append(o.events, event.KitchenOrdered{
			OrderID:    o.ID,
			LineItemID: item.ID,
			ItemType:   item.ItemType,
			Location:   o.Location,
			OrderedAt:  o.PlacedAt,
		})
	default:
		return fmt.Errorf("%s: unknown station %q", itemType, station)
	}

	o.lineItems = append(o.lineItems, item)
	return nil
}

// MarkItemReady records that the line item with the given ID is made.
// When the last item of the order is made, the order is fulfilled.
// Marking an item that is ready already changes nothing, so an event that arrives twice does no harm.
// It returns an error wrapping ErrLineItemNotFound if the order has no such item.
func (o *Order) MarkItemReady(id uuid.UUID) error {
	fmt.Println(id)
	fmt.Printf("%+v\n", o)
	i := slices.IndexFunc(o.lineItems, func(item LineItem) bool { return item.ID == id })
	if i == -1 {
		return fmt.Errorf("%w: %s in order %s", ErrLineItemNotFound, id, o.ID)
	}
	o.lineItems[i].Status = ItemReady

	// If no line item is pending, the order is fulfilled.
	notReady := func(item LineItem) bool { return item.Status != ItemReady }
	if !slices.ContainsFunc(o.lineItems, notReady) {
		o.status = OrderFulfilled
	}
	fmt.Printf("%+v\n", o)
	fmt.Println("---------")
	return nil
}

// LineItems returns a copy of the items of the order, in the order they were added.
func (o *Order) LineItems() []LineItem {
	return slices.Clone(o.lineItems)
}

// Events returns a copy of the events recorded by the order, in the order they happened.
func (o *Order) Events() []event.Event {
	return slices.Clone(o.events)
}

// Total is the sum of the prices of all items.
func (o *Order) Total() float64 {
	var total float64
	for _, item := range o.lineItems {
		total += item.Price
	}
	return total
}

// newID returns a version 7 UUID: it starts with the time, so IDs made later sort after IDs made earlier.
func newID() uuid.UUID {
	// NewV7 fails only if the system cannot give random bytes. Since Go 1.24 crypto/rand never fails.
	return uuid.Must(uuid.NewV7())
}
