package entity

import (
	"testing"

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
