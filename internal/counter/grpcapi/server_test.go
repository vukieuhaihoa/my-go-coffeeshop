package grpcapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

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

func newServer(t *testing.T, pub Publisher) *Server {
	t.Helper()
	log, err := logger.NewSlogLogger(io.Discard, "DEBUG")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	return NewServer(pub, log)
}

func TestPlaceOrderPublishesOneMessagePerStation(t *testing.T) {
	pub := &spyPublisher{}
	_, err := newServer(t, pub).PlaceOrder(context.Background(), &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: items("LATTE", "ESPRESSO"),
		KitchenItems: items("CROISSANT"),
	})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}

	if len(pub.sent) != 2 {
		t.Fatalf("expected 2 messages to be published, got %d", len(pub.sent))
	}

	if pub.sent[0].key != "orders.barista" {
		t.Errorf("expected first message to be published to barista queue, got %s", pub.sent[0].key)
	}

	if pub.sent[1].key != "orders.kitchen" {
		t.Errorf("expected second message to be published to kitchen queue, got %s", pub.sent[1].key)
	}

	body1 := event.OrderPlaced{}
	if err := json.Unmarshal(pub.sent[0].body, &body1); err != nil {
		t.Fatalf("unmarshal barista message: %v", err)
	}

	body2 := event.OrderPlaced{}
	if err := json.Unmarshal(pub.sent[1].body, &body2); err != nil {
		t.Fatalf("unmarshal kitchen message: %v", err)
	}

	if !slices.Equal(body1.Items, []string{"LATTE", "ESPRESSO"}) {
		t.Errorf("expected barista items to be [LATTE, ESPRESSO], got %v", body1.Items)
	}

	if !slices.Equal(body2.Items, []string{"CROISSANT"}) {
		t.Errorf("expected kitchen items to be [CROISSANT], got %v", body2.Items)
	}

	if body1.Location != commonv1.Location_LOCATION_ATLANTA.String() || body2.Location != commonv1.Location_LOCATION_ATLANTA.String() {
		t.Errorf("expected location to be ATLANTA, got %s and %s", body1.Location, body2.Location)
	}

	if body1.PlacedAt.IsZero() || body2.PlacedAt.IsZero() {
		t.Errorf("expected placed at to be set, got %s and %s", body1.PlacedAt, body2.PlacedAt)
	}
}

func TestPlaceOrderOnlyDrinks(t *testing.T) {
	pub := &spyPublisher{}
	_, err := newServer(t, pub).PlaceOrder(context.Background(), &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: items("LATTE", "ESPRESSO"),
		KitchenItems: nil,
	})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}

	if len(pub.sent) != 1 {
		t.Fatalf("expected 1 message to be published, got %d", len(pub.sent))
	}

	if pub.sent[0].key != "orders.barista" {
		t.Errorf("expected message to be published to barista queue, got %s", pub.sent[0].key)
	}

	body := event.OrderPlaced{}
	if err := json.Unmarshal(pub.sent[0].body, &body); err != nil {
		t.Fatalf("unmarshal barista message: %v", err)
	}

	if !slices.Equal(body.Items, []string{"LATTE", "ESPRESSO"}) {
		t.Errorf("expected barista items to be [LATTE, ESPRESSO], got %v", body.Items)
	}
}

func TestPlaceOrderErrors(t *testing.T) {
	tests := []struct {
		name     string
		modify   func(*counterv1.PlaceOrderRequest)
		pubErr   error
		wantCode codes.Code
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
			name: "broker down",
			modify: func(_ *counterv1.PlaceOrderRequest) {
				// không sửa request
			},
			pubErr:   errors.New("channel closed"),
			wantCode: codes.Unavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pub := &spyPublisher{err: tt.pubErr}
			req := &counterv1.PlaceOrderRequest{
				OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
				Location:     commonv1.Location_LOCATION_ATLANTA,
				BaristaItems: items("LATTE"),
				KitchenItems: nil,
			}
			if tt.modify != nil {
				tt.modify(req)
			}

			_, err := newServer(t, pub).PlaceOrder(context.Background(), req)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}

			st, ok := status.FromError(err)
			if !ok {
				t.Fatalf("expected gRPC status error, got %T", err)
			}

			if st.Code() != tt.wantCode {
				t.Errorf("expected code %v, got %v", tt.wantCode, st.Code())
			}

			if tt.pubErr == nil && len(pub.sent) != 0 {
				t.Errorf("expected no messages to be published, got %d", len(pub.sent))
			}
		})
	}
}
