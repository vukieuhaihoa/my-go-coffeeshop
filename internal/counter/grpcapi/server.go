// Package grpcapi implements the gRPC API of the counter service.
package grpcapi

import (
	"context"
	"encoding/json"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// Publisher sends a message to the order exchange with the given routing key.
type Publisher interface {
	Publish(ctx context.Context, routingKey string, body []byte) error
}

// Server implements the gRPC server for the counter service.
// It provides methods to handle order placement requests.
type Server struct {
	counterv1.UnimplementedCounterServiceServer
	pub Publisher
	log logger.Logger
}

var _ counterv1.CounterServiceServer = (*Server)(nil)

// NewServer creates a new instance of the gRPC server for the counter service.
// It initializes the server with the provided publisher and logger.
// Parameters:
//   - pub: The publisher instance used to send messages to the order exchange.
//   - log: The logger to be used for logging within the server.
//
// Returns:
//   - A pointer to a Server instance.
func NewServer(pub Publisher, log logger.Logger) *Server {
	return &Server{
		pub: pub,
		log: log,
	}
}

// PlaceOrder handles the PlaceOrder gRPC request by validating the request, preparing the order data, and publishing it to the appropriate order queues (barista and kitchen).
// Parameters:
//   - ctx: The context for managing the request's lifecycle.
//   - req: The PlaceOrderRequest containing the order details.
//
// Returns:
//   - A pointer to a PlaceOrderResponse indicating the success of the operation.
//   - An error if there was an issue processing the order.
func (s *Server) PlaceOrder(ctx context.Context, req *counterv1.PlaceOrderRequest) (*counterv1.PlaceOrderResponse, error) {
	if req.GetOrderSource() == commonv1.OrderSource_ORDER_SOURCE_UNSPECIFIED {
		return nil, status.Error(codes.InvalidArgument, "order_source is required")
	}

	if req.GetLocation() == commonv1.Location_LOCATION_UNSPECIFIED {
		return nil, status.Error(codes.InvalidArgument, "location is required")
	}

	barista, ok := itemNames(req.GetBaristaItems())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "barista_items: item_type is required")
	}

	kitchen, ok := itemNames(req.GetKitchenItems())
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "kitchen_items: item_type is required")
	}

	if len(barista) == 0 && len(kitchen) == 0 {
		return nil, status.Error(codes.InvalidArgument, "order has no items")
	}

	placeAt := time.Now()
	for _, part := range []struct {
		key   string
		items []string
	}{
		{event.BaristaOrderKey, barista},
		{event.KitchenOrderKey, kitchen},
	} {
		if len(part.items) == 0 {
			continue
		}

		body, err := json.Marshal(event.OrderPlaced{
			OrderSource:     req.GetOrderSource().String(),
			Location:        req.GetLocation().String(),
			LoyaltyMemberID: req.GetLoyaltyMemberId(),
			Items:           part.items,
			PlacedAt:        placeAt,
		})
		if err != nil {
			return nil, status.Error(codes.Internal, "encode order")
		}
		err = s.pub.Publish(ctx, part.key, body)
		if err != nil {
			s.log.Error("publish order", "routing_key", part.key, "error", err)
			return nil, status.Error(codes.Unavailable, "order queue is unavailable")
		}
	}

	return &counterv1.PlaceOrderResponse{}, nil
}

func itemNames(items []*counterv1.OrderItem) ([]string, bool) {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if item.GetItemType() == "" {
			return nil, false
		}
		names = append(names, item.GetItemType())
	}
	return names, true
}
