package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/counter/config"
	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/entity"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/catalog"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/grpcapi"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"

	amqp "github.com/rabbitmq/amqp091-go"
)

func startProduct(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	srv := grpc.NewServer()
	productv1.RegisterProductServiceServer(srv, grpcapi.NewServer(catalog.New()))
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(srv.Stop)

	return lis.Addr().String()
}

func testConfig(url, exchange string) *config.Config {
	cfg := &config.Config{}
	cfg.App = configs.App{
		Name:    "counter-test",
		Version: "0.1.0",
	}
	cfg.RabbitMQ.URL = url
	cfg.Exchange = exchange

	cfg.Postgres.URL = os.Getenv("POSTGRES_TEST_URL")
	cfg.MaxOpenConns = 2

	return cfg
}

func newTestConn(t *testing.T, lis *bufconn.Listener) *grpc.ClientConn {
	t.Helper()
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

	return conn
}

// loadOrder reads a placed order back from the database, and deletes it when the test ends.
func loadOrder(t *testing.T, url, id string) *entity.Order {
	t.Helper()
	orderID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("parse order ID %q: %v", id, err)
	}

	db, err := postgres.Open(context.Background(), url, postgres.WithRetry(1, 0))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM counter.orders WHERE id = $1", orderID)
		_ = db.Close()
	})

	order, err := store.NewOrders(db).ByID(context.Background(), orderID)
	if err != nil {
		t.Fatalf("load order %s: %v", orderID, err)
	}
	return order
}

func TestRunFailsWithoutRabbitMQ(t *testing.T) {
	lg, err := logger.NewSlogLogger(io.Discard, "debug")
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	cfg := testConfig("amqp://guest:guest@127.0.0.1:1/", "orders")
	err = New(cfg, lg).Run(context.Background(), bufconn.Listen(1<<20))
	if err == nil {
		t.Fatalf("Expected error, but got nil")
	}
	if !strings.Contains(err.Error(), "connect rabbitmq") {
		t.Fatalf("Expected error containing 'connect rabbitmq', but got: %v", err)
	}
}

func TestRunPublishesOrder(t *testing.T) {
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		t.Skip("RABBITMQ_TEST_URL not set, skipping test")
	}
	if os.Getenv("POSTGRES_TEST_URL") == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "DEBUG")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	cfg := testConfig(url, fmt.Sprintf("test.orders.%d", time.Now().UnixNano()))
	cfg.ProductAddr = startProduct(t)

	conn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		t.Fatalf("connect to RabbitMQ: %v", err)
	}
	t.Cleanup(func() {
		if cerr := conn.Close(); cerr != nil {
			t.Logf("close connection: %v", cerr)
		}
	})

	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	t.Cleanup(func() {
		if cherr := ch.Close(); cherr != nil {
			t.Logf("close channel: %v", cherr)
		}
	})

	err = ch.ExchangeDeclare(cfg.Exchange, amqp.ExchangeTopic, true, false, false, false, nil)
	if err != nil {
		t.Fatalf("declare exchange: %v", err)
	}

	t.Cleanup(func() {
		chErr := ch.ExchangeDelete(cfg.Exchange, false, false)
		if chErr != nil {
			t.Logf("delete exchange: %v", chErr)
		}
	})

	queue, err := ch.QueueDeclare("", false, false, true, false, nil)
	if err != nil {
		t.Fatalf("declare queue: %v", err)
	}
	t.Cleanup(func() {
		_, qErr := ch.QueueDelete(queue.Name, false, false, false)
		if qErr != nil {
			t.Logf("delete queue: %v", qErr)
		}
	})

	qErr := ch.QueueBind(queue.Name, event.BaristaOrderKey, cfg.Exchange, false, nil)
	if qErr != nil {
		t.Fatalf("bind queue: %v", qErr)
	}

	msgs, err := ch.Consume(queue.Name, "", true, false, false, false, nil)
	if err != nil {
		t.Fatalf("consume messages: %v", err)
	}

	lis := bufconn.Listen(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runErr := make(chan error, 1)
	go func() {
		app := New(cfg, lg)
		runErr <- app.Run(ctx, lis)
	}()

	client := counterv1.NewCounterServiceClient(newTestConn(t, lis))
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer rpcCancel()

	res, err := client.PlaceOrder(rpcCtx, &counterv1.PlaceOrderRequest{
		OrderSource:  commonv1.OrderSource_ORDER_SOURCE_WEB,
		Location:     commonv1.Location_LOCATION_ATLANTA,
		BaristaItems: []*counterv1.OrderItem{{ItemType: "LATTE"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	select {
	case d := <-msgs:
		if d.ContentType != "application/json" {
			t.Fatalf("expected content type 'application/json', got '%s'", d.ContentType)
		}
		if d.DeliveryMode != amqp.Persistent {
			t.Fatalf("expected delivery mode 'persistent', got '%d'", d.DeliveryMode)
		}

		var body event.BaristaOrdered
		err := json.Unmarshal(d.Body, &body)
		if err != nil {
			t.Fatalf("failed to unmarshal message: %v", err)
		}

		if body.ItemType != "LATTE" {
			t.Errorf("expected item type 'LATTE', got '%s'", body.ItemType)
		}
		if body.OrderID.String() != res.GetOrderId() {
			t.Errorf("expected order ID '%s', got '%s'", res.GetOrderId(), body.OrderID.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message received from RabbitMQ")
	}

	saved := loadOrder(t, cfg.Postgres.URL, res.GetOrderId())
	if items := saved.LineItems(); len(items) != 1 || items[0].ItemType != "LATTE" {
		t.Errorf("saved line items = %v, want one LATTE", items)
	}

	cancel()

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return in time after context cancellation")
	}

	logOutput := buf.String()
	if !bytes.Contains([]byte(logOutput), []byte("msg=rpc")) {
		t.Errorf("expected log output to contain 'msg=rpc', got %s", logOutput)
	}
	if !bytes.Contains([]byte(logOutput), []byte("PlaceOrder")) {
		t.Errorf("expected log output to contain 'PlaceOrder', got %s", logOutput)
	}
	if !bytes.Contains([]byte(logOutput), []byte("shutting down")) {
		t.Errorf("expected log output to contain 'shutting down', got %s", logOutput)
	}
	if !bytes.Contains([]byte(logOutput), []byte("msg=bye")) {
		t.Errorf("expected log output to contain 'msg=bye', got %s", logOutput)
	}
}

func TestRunFailsWithoutPostgres(t *testing.T) {
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		t.Skip("RABBITMQ_TEST_URL not set, skipping test")
	}

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "DEBUG")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	cfg := testConfig(url, fmt.Sprintf("test.orders.%d", time.Now().UnixNano()))
	cfg.ProductAddr = startProduct(t)
	cfg.Postgres.URL = "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable"

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = New(cfg, lg).Run(ctx, bufconn.Listen(1<<20))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "connect postgres") {
		t.Fatalf("expected error containing 'connect postgres', got %v", err)
	}
	t.Logf("Run: %v", err)
	if time.Since(start) < 300*time.Millisecond {
		t.Fatalf("expected Run to take at least 300ms, took %v", time.Since(start))
	}
}
