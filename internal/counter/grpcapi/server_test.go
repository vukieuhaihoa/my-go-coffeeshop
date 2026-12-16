package grpcapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// fakeOrders keeps saved orders in memory.
// If pub is set, it also remembers how many messages had been published when Save was called.
type fakeOrders struct {
	saved       []*domain.Order
	err         error
	deadline    time.Time
	hasDeadline bool
	pub         *spyPublisher
	sentAtSave  int

	recent    []*domain.Order // what Recent returns
	recentErr error           // what Recent fails with
	gotLimit  int             // the limit Recent was called with
}

func (f *fakeOrders) Save(ctx context.Context, o *domain.Order) error {
	f.deadline, f.hasDeadline = ctx.Deadline()
	if f.pub != nil {
		f.sentAtSave = len(f.pub.sent)
	}
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, o)
	return nil
}

func (f *fakeOrders) Recent(_ context.Context, limit int) ([]*domain.Order, error) {
	f.gotLimit = limit
	return f.recent, f.recentErr
}

// fakeMenu answers Prices from a map and remembers what it was asked.
type fakeMenu struct {
	prices      map[string]float64
	err         error
	asked       []string
	deadline    time.Time
	hasDeadline bool
}

func (m *fakeMenu) Prices(ctx context.Context, names []string) (map[string]float64, error) {
	m.asked = names
	m.deadline, m.hasDeadline = ctx.Deadline()
	if m.err != nil {
		return nil, m.err
	}
	return m.prices, nil
}

func newMenu() *fakeMenu {
	return &fakeMenu{prices: map[string]float64{"LATTE": 4.5, "ESPRESSO": 3.5, "CROISSANT": 3.25}}
}

type message struct {
	key  string
	body []byte
}

type spyPublisher struct {
	sent []message
	err  error
}

func (s *spyPublisher) Publish(_ context.Context, routingKey string, body []byte) error {
	if s.err != nil {
		return s.err
	}

	s.sent = append(s.sent, message{key: routingKey, body: body})
	return nil
}

func items(names ...string) []*counterv1.OrderItem {
	result := make([]*counterv1.OrderItem, len(names))
	for i, name := range names {
		result[i] = &counterv1.OrderItem{ItemType: name}
	}
	return result
}

func newServer(t *testing.T, m Menu, orders OrderRepository, pub Publisher) *Server {
	t.Helper()
	log, err := logger.NewSlogLogger(io.Discard, "DEBUG")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	return NewServer(m, orders, pub, log)
}

func TestPlaceOrderPublishesOneEventPerItem(t *testing.T) {
	m := newMenu()
	pub := &spyPublisher{}
	orders := &fakeOrders{pub: pub}

	res, err := newServer(t, m, orders, pub).PlaceOrder(context.Background(), &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: items("LATTE", "ESPRESSO"),
		KitchenItems: items("CROISSANT"),
	})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}
	if res.GetTotal() != 11.25 {
		t.Errorf("expected total 11.25, got %v", res.GetTotal())
	}
	orderID := res.GetOrderId()
	if orderID == "" {
		t.Error("expected order ID to be set, got empty string")
	}
	if len(pub.sent) != 3 {
		t.Fatalf("expected 3 messages to be published, got %d", len(pub.sent))
	}
	if len(orders.saved) != 1 {
		t.Fatalf("expected 1 order to be saved, got %d", len(orders.saved))
	}
	if orders.saved[0].ID.String() != orderID {
		t.Errorf("expected saved order ID %s, got %s", orderID, orders.saved[0].ID)
	}

	if !slices.Equal(m.asked, []string{"LATTE", "ESPRESSO", "CROISSANT"}) {
		t.Errorf("expected menu to be asked for [LATTE, ESPRESSO, CROISSANT], got %v", m.asked)
	}

	lineItemsID := []string{}

	wantKeys := []string{
		event.BaristaOrderKey,
		event.BaristaOrderKey,
		event.KitchenOrderKey,
	}
	for i, msg := range pub.sent {
		if msg.key != wantKeys[i] {
			t.Errorf("message %d: expected routing key %s, got %s", i, wantKeys[i], msg.key)
		}
		var body event.BaristaOrdered
		if err := json.Unmarshal(msg.body, &body); err != nil {
			t.Fatalf("message %d: unmarshal body: %v", i, err)
		}
		if body.OrderID.String() != orderID {
			t.Errorf("message %d: expected order ID %s, got %s", i, orderID, body.OrderID.String())
		}
		lineItemsID = append(lineItemsID, body.LineItemID.String())
	}
	if len(lineItemsID) != 3 {
		t.Fatalf("expected 3 line item IDs, got %d", len(lineItemsID))
	}
	if lineItemsID[0] == lineItemsID[1] || lineItemsID[0] == lineItemsID[2] || lineItemsID[1] == lineItemsID[2] {
		t.Errorf("expected line item IDs to be unique, got %v", lineItemsID)
	}
}

func TestPlaceOrderGivesTheMenuADeadline(t *testing.T) {
	m := newMenu()
	pub := &spyPublisher{}
	orders := &fakeOrders{pub: pub}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err := newServer(t, m, orders, pub).PlaceOrder(ctx, &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: items("LATTE"),
	})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}

	if !m.hasDeadline {
		t.Fatal("expected menu to have a deadline, got none")
	}
	if left := time.Until(m.deadline); left > menuTimeout {
		t.Errorf("menu deadline is %v away, want at most %v", left, menuTimeout)
	}
}

func TestPlaceOrderErrors(t *testing.T) {
	tests := []struct {
		name      string
		modify    func(*counterv1.PlaceOrderRequest)
		pubErr    error
		menuErr   error
		saveErr   error
		wantSaved int
		wantCode  codes.Code
	}{
		{
			name: "no source",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.OrderSource = commonv1.OrderSource_ORDER_SOURCE_UNSPECIFIED
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "no location",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.Location = commonv1.Location_LOCATION_UNSPECIFIED
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "no items",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.BaristaItems = nil
				r.KitchenItems = nil
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "empty item type",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.KitchenItems = items("")
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "item not on the menu",
			menuErr:  fmt.Errorf("%w: unknown item types: [PHO]", domain.ErrUnknownItem),
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "menu down",
			menuErr:  errors.New("connection refused"),
			wantCode: codes.Unavailable,
		},
		{
			name: "menu has no price",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.BaristaItems = items("MOCHA")
			},
			wantCode: codes.Internal,
		},
		{
			name: "barista_items: item_type is required",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.BaristaItems = items("")
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name: "kitchen_items: item_type is required",
			modify: func(r *counterv1.PlaceOrderRequest) {
				r.KitchenItems = items("")
			},
			wantCode: codes.InvalidArgument,
		},
		{
			name:      "broker down",
			pubErr:    errors.New("channel closed"),
			wantCode:  codes.Unavailable,
			wantSaved: 1,
		},
		{
			name:     "store down",
			saveErr:  errors.New("connection refused"),
			wantCode: codes.Unavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMenu()
			m.err = tt.menuErr

			pub := &spyPublisher{err: tt.pubErr}
			orders := &fakeOrders{pub: pub, err: tt.saveErr}
			req := &counterv1.PlaceOrderRequest{
				OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
				Location:     commonv1.Location_LOCATION_ATLANTA,
				BaristaItems: items("LATTE"),
				KitchenItems: nil,
			}
			if tt.modify != nil {
				tt.modify(req)
			}

			_, err := newServer(t, m, orders, pub).PlaceOrder(context.Background(), req)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}

			_, ok := status.FromError(err)
			if !ok {
				t.Fatalf("expected gRPC status error, got %T", err)
			}

			if status.Code(err) != tt.wantCode {
				t.Errorf("code = %v, want %v (error: %v)", status.Code(err), tt.wantCode, err)
			}
			if len(pub.sent) != 0 {
				t.Errorf("published %d messages, want none", len(pub.sent))
			}

			if len(orders.saved) != tt.wantSaved {
				t.Errorf("saved %d orders, want %d", len(orders.saved), tt.wantSaved)
			}
		})
	}
}

func TestPlaceOrderSavesBeforePublishing(t *testing.T) {
	pub := &spyPublisher{}
	orders := &fakeOrders{pub: pub}
	_, err := newServer(t, newMenu(), orders, pub).PlaceOrder(context.Background(), &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: items("LATTE", "ESPRESSO"),
	})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}
	if orders.sentAtSave != 0 {
		t.Errorf("expected 0 messages sent at save, got %d", orders.sentAtSave)
	}
	if !orders.hasDeadline {
		t.Fatal("expected orders to have a deadline, got none")
	}
	if left := time.Until(orders.deadline); left > saveTimeout {
		t.Errorf("orders deadline is %v away, want at most %v", left, saveTimeout)
	}
}

func TestListOrders(t *testing.T) {
	latte := domain.LineItem{ID: uuid.New(), ItemType: "LATTE", Price: 4.5, Station: domain.Barista, Status: domain.ItemReady}
	croissant := domain.LineItem{ID: uuid.New(), ItemType: "CROISSANT", Price: 3.25, Station: domain.Kitchen, Status: domain.ItemPending}
	placedAt := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	o := domain.RestoreOrder(uuid.New(), "ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "", domain.OrderPlaced,
		placedAt, []domain.LineItem{latte, croissant})

	// TODO: orders := &fakeOrders{recent: ...}; gọi ListOrders với request rỗng
	orders := &fakeOrders{recent: []*domain.Order{o}}
	got, err := newServer(t, newMenu(), orders, nil).ListOrders(context.Background(), &counterv1.ListOrdersRequest{})
	if err != nil {
		t.Fatalf("list orders: %v", err)
	}
	if orders.gotLimit != defaultListLimit {
		t.Errorf("got limit %d, want %d", orders.gotLimit, defaultListLimit)
	}
	if len(got.Orders) != 1 {
		t.Fatalf("got %d orders, want 1", len(got.Orders))
	}
	// TODO: đúng 1 order; kiểm tra Id, OrderSource (ORDER_SOURCE_WEB), Location, Status (PLACED),
	//       PlacedAt (got.GetPlacedAt().AsTime().Equal(placedAt)), Total (7.75)
	// TODO: trạng thái hai món là READY, PENDING (gợi ý: lo.Map ra []counterv1.ItemStatus rồi slices.Equal)
	if got.Orders[0].Id != o.ID.String() {
		t.Errorf("got order ID %s, want %s", got.Orders[0].Id, o.ID.String())
	}
	if got.Orders[0].OrderSource != commonv1.OrderSource_ORDER_SOURCE_WEB {
		t.Errorf("got order source %v, want ORDER_SOURCE_WEB", got.Orders[0].OrderSource)
	}
	if got.Orders[0].Location != commonv1.Location_LOCATION_ATLANTA {
		t.Errorf("got location %v, want LOCATION_ATLANTA", got.Orders[0].Location)
	}
	if got.Orders[0].Status != counterv1.OrderStatus_ORDER_STATUS_PLACED {
		t.Errorf("got status %v, want ORDER_STATUS_PLACED", got.Orders[0].Status)
	}
	if !got.Orders[0].PlacedAt.AsTime().Equal(placedAt) {
		t.Errorf("got placed at %v, want %v", got.Orders[0].PlacedAt.AsTime(), placedAt)
	}
	if got.Orders[0].Total != 7.75 {
		t.Errorf("got total %v, want 7.75", got.Orders[0].Total)
	}
	gotStatuses := lo.Map(got.Orders[0].LineItems, func(item *counterv1.LineItem, _ int) counterv1.ItemStatus {
		return item.Status
	})
	wantStatuses := []counterv1.ItemStatus{counterv1.ItemStatus_ITEM_STATUS_READY, counterv1.ItemStatus_ITEM_STATUS_PENDING}
	if !slices.Equal(gotStatuses, wantStatuses) {
		t.Errorf("got item statuses %v, want %v", gotStatuses, wantStatuses)
	}
}

func TestListOrdersLimit(t *testing.T) {
	tests := []struct {
		limit     int32
		wantLimit int        // what Recent must be asked for
		wantCode  codes.Code // codes.OK: no error
	}{
		{0, defaultListLimit, codes.OK},
		{5, 5, codes.OK},
		{maxListLimit, maxListLimit, codes.OK},
		{-1, 0, codes.InvalidArgument},
		{maxListLimit + 1, 0, codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.limit), func(t *testing.T) {
			orders := &fakeOrders{}
			_, err := newServer(t, newMenu(), orders, nil).ListOrders(context.Background(), &counterv1.ListOrdersRequest{
				Limit: tt.limit,
			})
			if status.Code(err) != tt.wantCode {
				t.Errorf("code = %v, want %v (error: %v)", status.Code(err), tt.wantCode, err)
			}
			if orders.gotLimit != tt.wantLimit {
				t.Errorf("got limit %d, want %d", orders.gotLimit, tt.wantLimit)
			}
		})
	}
}

func TestListOrdersStoreFails(t *testing.T) {
	orders := &fakeOrders{recentErr: errors.New("connection refused")}
	_, err := newServer(t, newMenu(), orders, nil).ListOrders(context.Background(), &counterv1.ListOrdersRequest{})
	if status.Code(err) != codes.Unavailable {
		t.Errorf("code = %v, want %v (error: %v)", status.Code(err), codes.Unavailable, err)
	}
}
