package tracker

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// fakeOrders knows one order, kept in memory. Update calls change on it, or fails with err.
// Unlike the real repository, it keeps what change did even when change fails.
type fakeOrders struct {
	order *domain.Order
	err   error
}

func (f *fakeOrders) Update(_ context.Context, id uuid.UUID, change func(*domain.Order) error) error {
	if f.err != nil {
		return f.err
	}
	if f.order == nil || f.order.ID != id {
		return errors.New("order not found")
	}
	return change(f.order)
}

// newOrder returns an order with one barista item per name.
func newOrder(t *testing.T, names ...string) *domain.Order {
	t.Helper()
	o := domain.NewOrder("ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "")
	for _, name := range names {
		if err := o.AddLineItem(name, 1.0, domain.Barista); err != nil {
			t.Fatalf("AddLineItem(%q): %v", name, err)
		}
	}
	return o
}

// drinkReady returns the body of a DrinkReady event.
func drinkReady(t *testing.T, orderID, lineItemID uuid.UUID) []byte {
	t.Helper()
	return []byte(`{"order_id":"` + orderID.String() + `","line_item_id":"` + lineItemID.String() + `","item_type":"LATTE"}`)
}

// newTracker returns a Tracker over orders, and the buffer its log goes to.
func newTracker(t *testing.T, orders OrderRepository) (*Tracker, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	return New(orders, lg), &buf
}

func TestDrinkReadyFulfilsTheOrderWithItsLastDrink(t *testing.T) {
	o := newOrder(t, "LATTE", "ESPRESSO")
	tr, buf := newTracker(t, &fakeOrders{order: o})
	latte, espresso := o.LineItems()[0].ID, o.LineItems()[1].ID
	const fulfilled = `msg="order fulfilled"`

	ctx := context.Background()
	// TODO: DrinkReady cho LATTE → không lỗi; o.Status() là OrderPlaced; log KHÔNG có fulfilled
	if err := tr.DrinkReady(ctx, drinkReady(t, o.ID, latte)); err != nil {
		t.Fatalf("DrinkReady: %v", err)
	}
	if o.Status() != domain.OrderPlaced {
		t.Errorf("o.Status() = %v, want %v", o.Status(), domain.OrderPlaced)
	}
	if count := bytes.Count(buf.Bytes(), []byte(fulfilled)); count != 0 {
		t.Errorf("log has %d fulfilled, want 0", count)
	}

	// TODO: DrinkReady cho ESPRESSO → không lỗi; OrderFulfilled; strings.Count(log, fulfilled) == 1
	if err := tr.DrinkReady(ctx, drinkReady(t, o.ID, espresso)); err != nil {
		t.Fatalf("DrinkReady again: %v", err)
	}
	if o.Status() != domain.OrderFulfilled {
		t.Errorf("o.Status() = %v, want %v", o.Status(), domain.OrderFulfilled)
	}
	if count := bytes.Count(buf.Bytes(), []byte(fulfilled)); count != 1 {
		t.Errorf("log has %d fulfilled after second DrinkReady, want 1", count)
	}

	// TODO: DrinkReady cho ESPRESSO lần nữa → không lỗi; strings.Count vẫn là 1
	if err := tr.DrinkReady(ctx, drinkReady(t, o.ID, espresso)); err != nil {
		t.Fatalf("DrinkReady third time: %v", err)
	}
	if count := bytes.Count(buf.Bytes(), []byte(fulfilled)); count != 1 {
		t.Errorf("log has %d fulfilled after third DrinkReady, want 1", count)
	}
}

func TestDrinkReadyErrors(t *testing.T) {
	o := newOrder(t, "LATTE")
	latte := o.LineItems()[0].ID

	tests := []struct {
		name    string
		body    []byte
		orders  *fakeOrders
		wantErr error // nil: any error will do
	}{
		{"invalid json", []byte(`ready!`), &fakeOrders{order: o}, nil},
		{"no order ID", drinkReady(t, uuid.Nil, latte), &fakeOrders{order: o}, nil},
		{"no line item ID", drinkReady(t, o.ID, uuid.Nil), &fakeOrders{order: o}, nil},
		{"unknown line item", drinkReady(t, o.ID, uuid.New()), &fakeOrders{order: o}, domain.ErrLineItemNotFound},
		{"database fails", drinkReady(t, o.ID, latte), &fakeOrders{err: errors.New("connection refused")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, _ := newTracker(t, tt.orders)
			err := tr.DrinkReady(context.Background(), tt.body)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
	if o.LineItems()[0].Status != domain.ItemPending {
		t.Errorf("o.LineItems()[0].Status() = %v, want %v", o.LineItems()[0].Status, domain.ItemPending)
	}
}
