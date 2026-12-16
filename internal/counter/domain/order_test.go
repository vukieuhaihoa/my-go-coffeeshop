package domain

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
)

func TestOrderAddLineItem(t *testing.T) {
	order := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	for _, it := range []struct {
		itemType string
		price    float64
		station  Station
	}{
		{"LATTE", 4.5, Barista},
		{"CAPPUCCINO", 4.5, Barista},
		{"CROISSANT", 3.25, Kitchen},
	} {
		if err := order.AddLineItem(it.itemType, it.price, it.station); err != nil {
			t.Fatalf("AddLineItem(%s): %v", it.itemType, err)
		}
	}
	if order.ID == uuid.Nil {
		t.Fatal("expected order ID to be set")
	}

	if order.Total() != 12.25 {
		t.Errorf("expected total 12.25, got %v", order.Total())
	}

	items := order.LineItems()
	events := order.Events()

	if len(items) != 3 {
		t.Fatalf("expected 3 line items, got %d", len(items))
	}

	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}

	wantEvents := []string{
		event.BaristaOrderKey,
		event.BaristaOrderKey,
		event.KitchenOrderKey,
	}
	for i, want := range wantEvents {
		if events[i].RoutingKey() != want {
			t.Errorf("event %d: expected routing key %s, got %s", i, want, events[i].RoutingKey())
		}
	}
	latte, ok := events[0].(event.BaristaOrdered)
	if !ok {
		t.Fatalf("expected event 0 to be BaristaOrdered, got %T", events[0])
	}
	if latte.ItemType != "LATTE" {
		t.Errorf("expected event 0 item type LATTE, got %s", latte.ItemType)
	}
	if latte.Location != "LOCATION_TEST" {
		t.Errorf("expected event 0 location LOCATION_TEST, got %s", latte.Location)
	}
	if latte.OrderedAt != order.PlacedAt {
		t.Errorf("expected event 0 ordered at %v, got %v", order.PlacedAt, latte.OrderedAt)
	}
	if latte.OrderID != order.ID {
		t.Errorf("expected event 0 order ID %v, got %v", order.ID, latte.OrderID)
	}
	if latte.LineItemID != items[0].ID {
		t.Errorf("expected event 0 line item ID %v, got %v", items[0].ID, latte.LineItemID)
	}
}

func TestOrderAddLineItemRejectsBadItems(t *testing.T) {
	order := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	tests := []struct {
		name     string
		itemType string
		price    float64
		station  Station
	}{
		{"no item type", "", 4.5, Barista},
		{"negative price", "LATTE", -1.0, Barista},
		{"wrong station", "LATTE", 4.5, "bar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := order.AddLineItem(tt.itemType, tt.price, tt.station); err == nil {
				t.Error("expected error, got nil")
			}
		})
	}
}

func TestOrderLineItemsReturnsACopy(t *testing.T) {
	order := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	err := order.AddLineItem("LATTE", 4.5, Barista)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	items := order.LineItems()
	if len(items) != 1 {
		t.Fatalf("expected 1 line item, got %d", len(items))
	}
	items[0].ItemType = "CHANGED"
	if order.LineItems()[0].ItemType != "LATTE" {
		t.Errorf("expected original line item to be unchanged, got %s", order.LineItems()[0].ItemType)
	}
}

func TestNewOrderGivesEachOrderANewID(t *testing.T) {
	order1 := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	order2 := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	if order1.ID == order2.ID {
		t.Errorf("expected different IDs, got %v and %v", order1.ID, order2.ID)
	}
}

func TestNewOrderUsesVersion7IDs(t *testing.T) {
	order := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	if order.ID.Version() != 7 {
		t.Errorf("expected version 7 UUID, got version %d", order.ID.Version())
	}
}

func TestRestoreOrderKeepsIDsAndRecordsNoEvents(t *testing.T) {
	lineItems := []LineItem{
		{ID: uuid.New(), ItemType: "LATTE", Price: 4.5, Station: Barista},
		{ID: uuid.New(), ItemType: "CROISSANT", Price: 3.25, Station: Kitchen},
	}
	id := uuid.New()
	order := RestoreOrder(id, "ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id", OrderFulfilled, time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC), lineItems)
	if order.ID != id {
		t.Fatalf("expected order ID %v, got %v", id, order.ID)
	}
	if order.Status() != OrderFulfilled {
		t.Errorf("expected order status Fulfilled, got %s", order.Status())
	}

	if len(order.LineItems()) != 2 {
		t.Fatalf("expected 2 line items, got %d", len(order.LineItems()))
	}
	if len(order.Events()) != 0 {
		t.Fatalf("expected 0 events, got %d", len(order.Events()))
	}

	if !order.PlacedAt.Equal(time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("expected placed at 2026-12-01 09:30:00 UTC, got %v", order.PlacedAt)
	}
	if order.OrderSource != "ORDER_SOURCE_TEST" {
		t.Errorf("expected order source ORDER_SOURCE_TEST, got %s", order.OrderSource)
	}
	if order.Location != "LOCATION_TEST" {
		t.Errorf("expected location LOCATION_TEST, got %s", order.Location)
	}
	if order.LoyaltyMemberID != "loyalty-member-id" {
		t.Errorf("expected loyalty member ID loyalty-member-id, got %s", order.LoyaltyMemberID)
	}
	if order.Total() != 7.75 {
		t.Errorf("expected total 7.75, got %v", order.Total())
	}

	if !slices.Equal(order.LineItems(), lineItems) {
		t.Errorf("expected line items %v, got %v", lineItems, order.LineItems())
	}

	lineItems[0].ItemType = "CHANGED"
	if order.LineItems()[0].ItemType != "LATTE" {
		t.Errorf("expected original line item to be unchanged, got %s", order.LineItems()[0].ItemType)
	}
}

func TestNewOrderIsPlaced(t *testing.T) {
	order := NewOrder("ORDER_SOURCE_TEST", "LOCATION_TEST", "loyalty-member-id")
	if order.Status() != OrderPlaced {
		t.Errorf("expected new order to have status Placed, got %s", order.Status())
	}
}

func TestOrderMarkItemReady(t *testing.T) {
	o := NewOrder("ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "")
	if err := o.AddLineItem("LATTE", 4.5, Barista); err != nil {
		t.Fatalf("failed to add LATTE: %v", err)
	}
	if err := o.AddLineItem("ESPRESSO", 4.5, Barista); err != nil {
		t.Fatalf("failed to add ESPRESSO: %v", err)
	}

	latte, espresso := o.LineItems()[0].ID, o.LineItems()[1].ID
	steps := []struct {
		name       string
		id         uuid.UUID
		wantItems  []ItemStatus
		wantStatus OrderStatus
	}{
		{"first drink", latte, []ItemStatus{ItemReady, ItemPending}, OrderPlaced},
		{"first drink again", latte, []ItemStatus{ItemReady, ItemPending}, OrderPlaced},
		{"last drink", espresso, []ItemStatus{ItemReady, ItemReady}, OrderFulfilled},
		{"last drink again", espresso, []ItemStatus{ItemReady, ItemReady}, OrderFulfilled},
	}

	for _, step := range steps {
		err := o.MarkItemReady(step.id)
		if err != nil {
			t.Fatalf("%s: failed to mark item as ready: %v", step.name, err)
		}

		got := []ItemStatus{o.LineItems()[0].Status, o.LineItems()[1].Status}
		if !slices.Equal(got, step.wantItems) {
			t.Errorf("%s: expected item statuses %v, got %v", step.name, step.wantItems, got)
		}
		if o.Status() != step.wantStatus {
			t.Errorf("%s: expected order status %s, got %s", step.name, step.wantStatus, o.Status())
		}
	}
}

func TestOrderMarkItemReadyUnknownItem(t *testing.T) {
	o := NewOrder("ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "")
	if err := o.AddLineItem("LATTE", 4.5, Barista); err != nil {
		t.Fatalf("failed to add LATTE: %v", err)
	}

	err := o.MarkItemReady(uuid.New())
	if err == nil {
		t.Fatalf("expected error when marking unknown item as ready, got nil")
	}
	if !errors.Is(err, ErrLineItemNotFound) {
		t.Errorf("expected error %v, got %v", ErrLineItemNotFound, err)
	}
	if o.LineItems()[0].Status != ItemPending {
		t.Errorf("expected LATTE to be ItemPending, got %s", o.LineItems()[0].Status)
	}
	if o.Status() != OrderPlaced {
		t.Errorf("expected order to be OrderPlaced, got %s", o.Status())
	}
}
