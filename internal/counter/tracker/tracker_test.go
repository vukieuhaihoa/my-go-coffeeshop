package tracker

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// fakeOrders keeps the IDs it is asked to mark, or fails with err.
type fakeOrders struct {
	err    error
	marked []uuid.UUID
}

func (f *fakeOrders) MarkItemReady(_ context.Context, id uuid.UUID) error {
	if f.err != nil {
		return f.err
	}
	f.marked = append(f.marked, id)
	return nil
}

func TestDrinkReady(t *testing.T) {
	// TODO: 4 ca:
	//   "drink ready": body đủ → không lỗi, marked đúng một ID
	//   "no line item ID": thiếu line_item_id → lỗi, không mark gì
	//   "invalid json": `ready!` → lỗi
	//   "database fails": fakeOrders{err: errors.New("connection refused")} → lỗi
	tests := []struct {
		name    string
		body    []byte
		orders  *fakeOrders
		wantErr bool
	}{
		{
			name:    "drink ready",
			body:    []byte(`{"order_id":"00000000-0000-0000-0000-000000000001","line_item_id":"00000000-0000-0000-0000-000000000002","item_type":"LATTE"}`),
			orders:  &fakeOrders{},
			wantErr: false,
		},
		{
			name:    "no line item ID",
			body:    []byte(`{"order_id":"00000000-0000-0000-0000-000000000001","item_type":"LATTE"}`),
			orders:  &fakeOrders{},
			wantErr: true,
		},
		{
			name:    "invalid json",
			body:    []byte(`ready!`),
			orders:  &fakeOrders{},
			wantErr: true,
		},
		{
			name:    "database fails",
			body:    []byte(`{"order_id":"00000000-0000-0000-0000-000000000001","line_item_id":"00000000-0000-0000-0000-000000000002","item_type":"LATTE"}`),
			orders:  &fakeOrders{err: errors.New("connection refused")},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			lg, err := logger.NewSlogLogger(&buf, "debug")
			if err != nil {
				t.Fatalf("Failed to create logger: %v", err)
			}
			tracker := &Tracker{orders: tt.orders, log: lg}
			err = tracker.DrinkReady(context.Background(), tt.body)
			if (err != nil) != tt.wantErr {
				t.Errorf("DrinkReady() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
		})
	}
}
