package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/counter/config"
	commonv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/common/v1"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	productv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/product/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/catalog"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/product/grpcapi"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"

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
	cfg.ConnectAttempts = 1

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

// deleteOutboxAfter deletes the outbox rows of exchange when the test ends, even if it fails early.
func deleteOutboxAfter(t *testing.T, url, exchange string) {
	t.Helper()
	t.Cleanup(func() {
		db, err := postgres.Open(context.Background(), url, postgres.WithRetry(1, 0))
		if err != nil {
			t.Errorf("open database: %v", err)
			return
		}
		defer func() { _ = db.Close() }()
		if _, err := db.ExecContext(context.Background(), "DELETE FROM counter.outbox WHERE exchange = $1", exchange); err != nil {
			t.Errorf("delete outbox rows of %s: %v", exchange, err)
		}
	})
}

// loadOrder reads a placed order back from the database, and deletes it when the test ends.
func loadOrder(t *testing.T, url, exchange, id string) *domain.Order {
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

	order, err := store.NewOrders(db, exchange).ByID(context.Background(), orderID)
	if err != nil {
		t.Fatalf("load order %s: %v", orderID, err)
	}
	return order
}

// waitForItemStatus fails the test if the line item does not have status want within 3 seconds.
func waitForItemStatus(t *testing.T, url string, id uuid.UUID, want domain.ItemStatus) {
	t.Helper()
	db, err := postgres.Open(context.Background(), url, postgres.WithRetry(1, 0))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	deadline := time.Now().Add(3 * time.Second)
	for {
		var status domain.ItemStatus
		err := db.QueryRowContext(context.Background(), "SELECT status FROM counter.line_items WHERE id = $1", id).Scan(&status)
		if err != nil {
			t.Fatalf("query line item status: %v", err)
		}
		if status == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("line item %s has status %s, want %s", id, status, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunFailsWithoutRabbitMQ(t *testing.T) {
	// Postgres opens first, so this test needs one.
	if os.Getenv("POSTGRES_TEST_URL") == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}

	lg, err := logger.NewSlogLogger(io.Discard, "debug")
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	// Not "orders": the relay of this test must not touch the outbox rows of the counter in Docker.
	cfg := testConfig("amqp://127.0.0.1:1/", "test.orders.no-rabbitmq")
	cfg.ProductAddr = "127.0.0.1:1" // doesn't matter, just needs to be set

	err = New(cfg, lg).Run(context.Background(), bufconn.Listen(1<<20))
	if err == nil {
		t.Fatalf("Expected error, but got nil")
	}
	if !strings.Contains(err.Error(), "dial rabbitmq") {
		t.Fatalf("Expected error containing 'dial rabbitmq', but got: %v", err)
	}
}

func TestRunPublishesOrder(t *testing.T) {
	url := rabbitmqtest.URL(t)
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

	ch := rabbitmqtest.Channel(t, url)
	topo := rabbitmqtest.Topology(t, ch)
	cfg := testConfig(url, topo.Exchange)
	cfg.ProductAddr = startProduct(t)

	deleteOutboxAfter(t, cfg.Postgres.URL, topo.Exchange)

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
		KitchenItems: []*counterv1.OrderItem{{ItemType: "CROISSANT"}},
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	d := rabbitmqtest.Receive(t, ch, topo.BaristaQueue)
	if d.ContentType != "application/json" {
		t.Fatalf("expected content type 'application/json', got '%s'", d.ContentType)
	}
	if d.DeliveryMode != amqp.Persistent {
		t.Fatalf("expected delivery mode 'persistent', got '%d'", d.DeliveryMode)
	}
	// The relay sends the ID of the outbox row as the MessageId.
	if _, err = uuid.Parse(d.MessageId); err != nil {
		t.Errorf("MessageId = %q, want a UUID: %v", d.MessageId, err)
	}

	var body event.BaristaOrdered
	err = json.Unmarshal(d.Body, &body)
	if err != nil {
		t.Fatalf("failed to unmarshal message: %v", err)
	}

	if body.ItemType != "LATTE" {
		t.Errorf("expected item type 'LATTE', got '%s'", body.ItemType)
	}
	if body.OrderID.String() != res.GetOrderId() {
		t.Errorf("expected order ID '%s', got '%s'", res.GetOrderId(), body.OrderID.String())
	}

	var food event.KitchenOrdered
	err = json.Unmarshal(rabbitmqtest.Receive(t, ch, topo.KitchenQueue).Body, &food)
	if err != nil {
		t.Fatalf("decode KitchenOrdered: %v", err)
	}
	if food.ItemType != "CROISSANT" {
		t.Errorf("expected kitchen item type 'CROISSANT', got '%s'", food.ItemType)
	}
	if food.ItemType != "CROISSANT" || food.OrderID != body.OrderID {
		t.Errorf("KitchenOrdered = %+v, want a CROISSANT of order %s", food, body.OrderID)
	}

	saved := loadOrder(t, cfg.Postgres.URL, topo.Exchange, res.GetOrderId())
	if items := saved.LineItems(); len(items) != 2 || items[0].ItemType != "LATTE" || items[1].ItemType != "CROISSANT" {
		t.Errorf("saved order = %+v, want 2 items LATTE and CROISSANT", saved)
	}

	ready, err := json.Marshal(event.DrinkReady{OrderID: body.OrderID, LineItemID: body.LineItemID, ItemType: "LATTE"})
	if err != nil {
		t.Fatalf("marshal DrinkReady: %v", err)
	}

	err = ch.PublishWithContext(context.Background(), topo.Exchange, event.DrinkReadyKey, false, false,
		amqp.Publishing{ContentType: "application/json", Body: ready})
	if err != nil {
		t.Fatalf("publish DrinkReady: %v", err)
	}

	waitForItemStatus(t, cfg.Postgres.URL, body.LineItemID, domain.ItemReady)

	// Pretend to be the kitchen too: the croissant is the last item, so the order is fulfilled.
	foodReady, err := json.Marshal(event.FoodReady{OrderID: food.OrderID, LineItemID: food.LineItemID, ItemType: "CROISSANT"})
	if err != nil {
		t.Fatalf("marshal FoodReady: %v", err)
	}
	err = ch.PublishWithContext(context.Background(), topo.Exchange, event.FoodReadyKey, false, false,
		amqp.Publishing{ContentType: "application/json", Body: foodReady})
	if err != nil {
		t.Fatalf("publish FoodReady: %v", err)
	}
	waitForItemStatus(t, cfg.Postgres.URL, food.LineItemID, domain.ItemReady)

	list, err := client.ListOrders(rpcCtx, &counterv1.ListOrdersRequest{Limit: 100})
	if err != nil {
		t.Fatalf("ListOrders: %v", err)
	}
	ours := lo.Filter(list.GetOrders(), func(o *counterv1.Order, _ int) bool { return o.GetId() == res.GetOrderId() })
	if len(ours) != 1 {
		t.Fatalf("expected to find our order in ListOrders, got %v", ours)
	}
	if ours[0].GetStatus() != counterv1.OrderStatus_ORDER_STATUS_FULFILLED {
		t.Errorf("got order status %v, want ORDER_STATUS_FULFILLED", ours[0].GetStatus())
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

	if !strings.Contains(logOutput, "item ready") {
		t.Errorf("expected log output to contain 'item ready', got %s", logOutput)
	}
	if !strings.Contains(logOutput, `msg="order fulfilled"`) {
		t.Errorf("expected log output to contain 'order fulfilled', got %s", logOutput)
	}
}

func TestRunFailsWithoutPostgres(t *testing.T) {
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "DEBUG")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	cfg := testConfig("amqp://127.0.0.1:1/", "orders")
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
	if d := time.Since(start); d > time.Second {
		t.Errorf("expected Run to fail quickly, took %v", d)
	}
}
