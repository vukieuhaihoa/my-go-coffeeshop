// Package menu asks the product service which items the shop sells and at what price.
package menu

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
)

// Client calls the product service over gRPC.
type Client struct {
	api productv1.ProductServiceClient
}

// NewClient returns a Client that sends its requests over conn.
func NewClient(conn grpc.ClientConnInterface) *Client {
	return &Client{api: productv1.NewProductServiceClient(conn)}
}

// Prices returns the price of every item in names, keyed by name.
// If an item is not on the menu, the error wraps domain.ErrUnknownItem.
func (c *Client) Prices(ctx context.Context, names []string) (map[string]float64, error) {
	if len(names) == 0 {
		return map[string]float64{}, nil
	}

	res, err := c.api.GetItemsByType(ctx, &productv1.GetItemsByTypeRequest{ItemTypes: strings.Join(names, ",")})
	if status.Code(err) == codes.InvalidArgument {
		return nil, fmt.Errorf("%w: %s", domain.ErrUnknownItem, status.Convert(err).Message())
	}
	if err != nil {
		return nil, fmt.Errorf("get items by type: %w", err)
	}

	prices := make(map[string]float64, len(res.GetItems()))
	for _, item := range res.GetItems() {
		prices[item.GetName()] = item.GetPrice()
	}
	return prices, nil
}
