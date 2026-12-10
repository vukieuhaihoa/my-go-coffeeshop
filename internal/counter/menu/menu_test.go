package menu

import (
	"context"
	"errors"
	"maps"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/catalog"

	productapi "github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/grpcapi"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	productv1.RegisterProductServiceServer(srv, productapi.NewServer(catalog.New()))

	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to create gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewClient(conn)
}

func TestPrices(t *testing.T) {
	client := newTestClient(t)

	prices, err := client.Prices(context.Background(), []string{"LATTE", "CROISSANT"})
	if err != nil {
		t.Fatalf("Prices failed: %v", err)
	}

	if len(prices) != 2 {
		t.Fatalf("expected 2 prices, got %d", len(prices))
	}
	want := map[string]float64{
		"LATTE":     4.5,
		"CROISSANT": 3.25,
	}
	if !maps.Equal(want, prices) {
		t.Errorf("expected prices %v, got %v", want, prices)
	}
}

func TestPricesUnknownItem(t *testing.T) {
	client := newTestClient(t)

	_, err := client.Prices(context.Background(), []string{"PHO"})
	if err == nil {
		t.Fatal("expected error for unknown item, got nil")
	}
	if !errors.Is(err, domain.ErrUnknownItem) {
		t.Fatalf("expected ErrUnknownItem, got %v", err)
	}
}

func TestPricesProductDown(t *testing.T) {
	conn, err := grpc.NewClient("127.0.0.1:1", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("create gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err = NewClient(conn).Prices(ctx, []string{"LATTE"})
	if err == nil {
		t.Fatal("expected error when product service is down, got nil")
	}
	if errors.Is(err, domain.ErrUnknownItem) {
		t.Fatalf("unexpected ErrUnknownItem, got %v", err)
	}
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("expected Unavailable error, got %v", err)
	}
}
