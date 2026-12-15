// Package grpcapi implements the gRPC API of the counter service.
package grpcapi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/samber/lo"

	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

const (
	// menuTimeout is how long PlaceOrder waits for the product service.
	menuTimeout = time.Second

	// saveTimeout is how long PlaceOrder waits for the database.
	saveTimeout = 2 * time.Second

	// listTimeout is how long ListOrders waits for the database.
	listTimeout = 2 * time.Second

	// defaultListLimit is how many orders ListOrders returns when the request does not say.
	defaultListLimit = 20

	// maxListLimit is the most orders ListOrders returns at once.
	maxListLimit = 100
)

// OrderRepository keeps the orders the counter has taken.
type OrderRepository interface {
	// Save stores a new order with all its line items, or nothing at all.
	Save(ctx context.Context, o *domain.Order) error

	// Recent returns the latest orders, the newest first, at most limit of them, each with all its items.
	Recent(ctx context.Context, limit int) ([]*domain.Order, error)
}

// Menu tells the price of the items the shop sells.
// Prices returns an error wrapping menu.ErrUnknownItem if an item is not on the menu.
type Menu interface {
	// Prices returns the price of every item in names, keyed by name.
	// If an item is not on the menu, the error wraps domain.ErrUnknownItem.
	Prices(ctx context.Context, names []string) (map[string]float64, error)
}

// Publisher sends a message to the order exchange with the given routing key.
type Publisher interface {
	Publish(ctx context.Context, routingKey string, body []byte) error
}

// Server implements the gRPC server for the counter service.
// It provides methods to handle order placement requests.
type Server struct {
	counterv1.UnimplementedCounterServiceServer
	menu   Menu
	orders OrderRepository
	pub    Publisher
	log    logger.Logger
}

var _ counterv1.CounterServiceServer = (*Server)(nil)

// NewServer creates a new instance of the gRPC server for the counter service.
// It initializes the server with the provided publisher and logger.
// Parameters:
//   - m: The menu instance used to look up item prices.
//   - orders: The order repository used to save orders.
//   - pub: The publisher instance used to send messages to the order exchange.
//   - log: The logger to be used for logging within the server.
//
// Returns:
//   - A pointer to a Server instance.
func NewServer(m Menu, orders OrderRepository, pub Publisher, log logger.Logger) *Server {
	return &Server{
		menu:   m,
		orders: orders,
		pub:    pub,
		log:    log,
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

	prices, err := s.prices(ctx, slices.Concat(barista, kitchen))
	if err != nil {
		return nil, err
	}

	order := domain.NewOrder(req.GetOrderSource().String(), req.GetLocation().String(), req.GetLoyaltyMemberId())
	for _, part := range []struct {
		station domain.Station
		items   []string
	}{
		{domain.Barista, barista},
		{domain.Kitchen, kitchen},
	} {
		for _, item := range part.items {
			if err := order.AddLineItem(item, prices[item], part.station); err != nil {
				s.log.Error("add line item", "order_id", order.ID, "error", err)
				return nil, status.Error(codes.Internal, "create order")
			}
		}
	}

	if err := s.save(ctx, order); err != nil {
		return nil, err
	}

	for _, e := range order.Events() {
		body, err := json.Marshal(e)
		if err != nil {
			s.log.Error("marshal event", "order_id", order.ID, "error", err)
			return nil, status.Error(codes.Internal, "encode event")
		}
		if err := s.pub.Publish(ctx, e.RoutingKey(), body); err != nil {
			s.log.Error("publish event", "order_id", order.ID, "routing_key", e.RoutingKey(), "error", err)
			return nil, status.Error(codes.Unavailable, "order queue is unavailable")
		}
	}

	s.log.Info("order placed", "order_id", order.ID, "items", len(order.LineItems()), "total", order.Total())
	return &counterv1.PlaceOrderResponse{
		OrderId: order.ID.String(),
		Total:   order.Total(),
	}, nil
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

func (s *Server) prices(ctx context.Context, names []string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, menuTimeout)
	defer cancel()

	prices, err := s.menu.Prices(ctx, names)
	if errors.Is(err, domain.ErrUnknownItem) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err != nil {
		s.log.Error("look up prices", "error", err)
		return nil, status.Error(codes.Unavailable, "menu is unavailable")
	}

	return prices, nil
}

func (s *Server) save(ctx context.Context, o *domain.Order) error {
	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()

	if err := s.orders.Save(ctx, o); err != nil {
		s.log.Error("save order", "order_id", o.ID, "error", err)
		return status.Error(codes.Unavailable, "order store is unavailable")
	}

	return nil
}

// ListOrders returns the latest orders, the newest first, with the status of each order and of each item.
func (s *Server) ListOrders(ctx context.Context, req *counterv1.ListOrdersRequest) (*counterv1.ListOrdersResponse, error) {
	limit := int(req.GetLimit())
	if limit < 0 || limit > maxListLimit {
		return nil, status.Errorf(codes.InvalidArgument, "limit must be between 0 and %d, got %d", maxListLimit, limit)
	}
	if limit == 0 {
		limit = defaultListLimit
	}

	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()

	orders, err := s.orders.Recent(ctx, limit)
	if err != nil {
		s.log.Error("list orders", "limit", limit, "error", err)
		return nil, status.Error(codes.Unavailable, "order store is unavailable")
	}

	return &counterv1.ListOrdersResponse{
		Orders: lo.Map(orders, func(o *domain.Order, _ int) *counterv1.Order { return toProtoOrder(o) }),
	}, nil
}

// orderStatuses and itemStatuses translate the statuses of the domain into those of the API.
// A status missing here becomes the zero value, ..._UNSPECIFIED.
var (
	orderStatuses = map[domain.OrderStatus]counterv1.OrderStatus{
		domain.OrderPlaced:    counterv1.OrderStatus_ORDER_STATUS_PLACED,
		domain.OrderFulfilled: counterv1.OrderStatus_ORDER_STATUS_FULFILLED,
	}
	itemStatuses = map[domain.ItemStatus]counterv1.ItemStatus{
		domain.ItemPending: counterv1.ItemStatus_ITEM_STATUS_PENDING,
		domain.ItemReady:   counterv1.ItemStatus_ITEM_STATUS_READY,
	}
)

// toProtoOrder turns an order of the domain into the Order message of the API.
func toProtoOrder(o *domain.Order) *counterv1.Order {
	return &counterv1.Order{
		Id: o.ID.String(),
		// PlaceOrder stored the names of the enums ("ORDER_SOURCE_WEB"); _value turns a name back into its number.
		OrderSource:     commonv1.OrderSource(commonv1.OrderSource_value[o.OrderSource]),
		Location:        commonv1.Location(commonv1.Location_value[o.Location]),
		LoyaltyMemberId: o.LoyaltyMemberID,
		Status:          orderStatuses[o.Status()],
		PlacedAt:        timestamppb.New(o.PlacedAt),
		Total:           o.Total(),
		LineItems: lo.Map(o.LineItems(), func(item domain.LineItem, _ int) *counterv1.LineItem {
			return &counterv1.LineItem{
				Id:       item.ID.String(),
				ItemType: item.ItemType,
				Price:    item.Price,
				Status:   itemStatuses[item.Status],
			}
		}),
	}
}
