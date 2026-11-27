// Package gateway provides the implementation of the proxy gateway for the coffee shop application.
package gateway

import (
	"context"
	"fmt"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
)

// New creates a new HTTP handler that serves as a gateway to the product and counter gRPC services.
// It registers the gRPC services with the HTTP multiplexer and returns the configured handler.
// Parameters:
//   - ctx: The context for managing the lifecycle of the gateway.
//   - product: The gRPC client connection to the product service.
//   - counter: The gRPC client connection to the counter service.
//
// Returns:
//   - http.Handler: The configured HTTP handler.
//   - error: An error if the gateway could not be created.
func New(ctx context.Context, product, counter *grpc.ClientConn) (http.Handler, error) {
	mux := runtime.NewServeMux()
	if err := productv1.RegisterProductServiceHandler(ctx, mux, product); err != nil {
		return nil, fmt.Errorf("register product handler: %w", err)
	}
	if err := counterv1.RegisterCounterServiceHandler(ctx, mux, counter); err != nil {
		return nil, fmt.Errorf("register counter handler: %w", err)
	}
	return mux, nil
}
