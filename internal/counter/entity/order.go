// Package entity holds the business objects of the counter: an order and its line items.
package entity

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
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

	lineItems []LineItem
	events    []event.Event
}

// NewOrder returns an empty order with a new ID.
func NewOrder(orderSource, location, loyaltyMemberID string) *Order {
	return &Order{
		ID:              uuid.New(),
		OrderSource:     orderSource,
		Location:        location,
		LoyaltyMemberID: loyaltyMemberID,
		PlacedAt:        time.Now(),
	}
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
		ID:       uuid.New(),
		ItemType: itemType,
		Price:    price,
		Station:  station,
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
