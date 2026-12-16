package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	counterapi "github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/grpcapi"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/menu"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/catalog"
	productapi "github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/grpcapi"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// nopOrders accepts every order and keeps none.
type nopOrders struct{}

func (nopOrders) Save(context.Context, *domain.Order) error { return nil }

func (nopOrders) Recent(context.Context, int) ([]*domain.Order, error) { return nil, nil }

// nopPublisher accepts every message and sends it nowhere.
type nopPublisher struct{}

func (nopPublisher) Publish(context.Context, string, []byte) error { return nil }

func newTestGateway(t *testing.T) http.Handler {
	t.Helper()

	ls := bufconn.Listen(1 << 20)

	lg, err := logger.NewSlogLogger(io.Discard, "DEBUG")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return ls.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to create gRPC client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	srv := grpc.NewServer()
	productv1.RegisterProductServiceServer(srv, productapi.NewServer(catalog.New()))
	counterv1.RegisterCounterServiceServer(srv, counterapi.NewServer(menu.NewClient(conn), nopOrders{}, nopPublisher{}, lg))

	go func() { _ = srv.Serve(ls) }()
	t.Cleanup(srv.Stop)

	gw, err := New(context.Background(), conn, conn)
	if err != nil {
		t.Fatalf("failed to create gateway: %v", err)
	}
	return gw
}

func TestGatewayProduct(t *testing.T) {
	h := newTestGateway(t)
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantCode   float64
	}{
		{
			name:       "GetItemTypes",
			method:     http.MethodGet,
			path:       "/v1/api/item-types",
			wantStatus: 200,
			wantCode:   -1,
		},
		{
			name:       "unknown",
			method:     http.MethodGet,
			path:       "/v1/api/items-by-types/PHO",
			wantStatus: 400,
			wantCode:   3,
		},
		{
			name:       "GetItemsByType",
			method:     http.MethodGet,
			path:       "/v1/api/items-by-types/ESPRESSO,CAPPUCCINO",
			wantStatus: 200,
			wantCode:   -1,
		},
		{
			name:       "wrong method",
			method:     http.MethodPost,
			path:       "/v1/api/items-by-types/ESPRESSO,CAPPUCCINO",
			wantStatus: 501,
			wantCode:   12,
		},
		{
			name:       "not found",
			method:     http.MethodGet,
			path:       "/v1/api/xxx/UNKNOWN",
			wantStatus: 404,
			wantCode:   5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, tt.path, nil)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tt.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tt.wantStatus)
			}

			var body map[string]interface{}
			err = json.Unmarshal(w.Body.Bytes(), &body)
			if err != nil {
				t.Fatalf("failed to unmarshal response: %v", err)
			}

			if code, ok := body["code"].(float64); ok && code != tt.wantCode {
				t.Errorf("got code %v, want %v", code, tt.wantCode)
			}
		})
	}
}

func TestGatewayCounter(t *testing.T) {
	h := newTestGateway(t)
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "enum names",
			body:       `{"orderSource":"ORDER_SOURCE_WEB","location":"LOCATION_ATLANTA","baristaItems":[{"itemType":"LATTE"}]}`,
			wantStatus: 200,
		},
		{
			name:       "enum numbers",
			body:       `{"orderSource":2,"location":1,"baristaItems":[{"itemType":"LATTE"}]}`,
			wantStatus: 200,
		},
		{
			name:       "no items",
			body:       `{"orderSource":"ORDER_SOURCE_WEB","location":"LOCATION_ATLANTA"}`,
			wantStatus: 400,
		},
		{
			name:       "unknown location",
			body:       `{"orderSource":"ORDER_SOURCE_WEB","location":"LOCATION_HANOI","baristaItems":[{"itemType":"LATTE"}]}`,
			wantStatus: 400,
		},
		{
			name:       "not json",
			body:       "latte please",
			wantStatus: 400,
		},
		{
			name:       "not on the menu",
			body:       `{"orderSource":"ORDER_SOURCE_WEB","location":"LOCATION_ATLANTA","baristaItems":[{"itemType":"PHO"}]}`,
			wantStatus: 400,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, "/v1/api/orders", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			t.Logf("response body: %s", w.Body.String())
			if w.Code != tt.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tt.wantStatus)
			}
		})
	}
}

func TestGatewayListOrders(t *testing.T) {
	h := newTestGateway(t)
	tests := []struct {
		url        string
		wantStatus int
	}{
		{"/v1/api/orders", 200},
		{"/v1/api/orders?limit=5", 200},
		{"/v1/api/orders?limit=101", 400},
		{"/v1/api/orders?limit=five", 400},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tt.url, http.NoBody)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			t.Logf("response body: %s", w.Body.String())
			if w.Code != tt.wantStatus {
				t.Errorf("got status %d, want %d", w.Code, tt.wantStatus)
			}
		})
	}
}

func TestGatewayJSONShape(t *testing.T) {
	h := newTestGateway(t)
	req, err := http.NewRequest(http.MethodGet, "/v1/api/item-types", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("got status %d, want %d", w.Code, http.StatusOK)
	}

	var body struct {
		ItemTypes []map[string]any
	}
	err = json.Unmarshal(w.Body.Bytes(), &body)
	if err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if len(body.ItemTypes) != 10 {
		t.Errorf("expected 10 item types, got %d", len(body.ItemTypes))
	}
}
