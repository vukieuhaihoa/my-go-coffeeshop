package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/kitchen/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"
)

// syncBuffer is a bytes.Buffer that one goroutine can write while another one reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitForLog fails the test if buf does not contain want within 3 seconds,
// or if Run returns before that.
func waitForLog(t *testing.T, buf *syncBuffer, runErr <-chan error, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !strings.Contains(buf.String(), want) {
		select {
		case err := <-runErr:
			t.Fatalf("Run returned before log contained %q: %v", want, err)
		case <-deadline:
			t.Fatalf("log never contained %q:\n%s", want, buf.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// postgresURL returns POSTGRES_TEST_URL, or skips the test when it is not set.
func postgresURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("POSTGRES_TEST_URL")
	if url == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}
	return url
}

func testConfig(rabbitURL, exchange, postgresURL string) *config.Config {
	cfg := &config.Config{}
	cfg.Name = "kitchen-test"
	cfg.RabbitMQ.URL = rabbitURL
	cfg.Exchange = exchange
	cfg.ConnectAttempts = 1

	cfg.Postgres.URL = postgresURL
	cfg.MaxOpenConns = 2

	return cfg
}

func TestRunFailsWithoutPostgres(t *testing.T) {
	lg, err := logger.NewSlogLogger(&syncBuffer{}, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	// Nobody listens on port 1. The timeout stops Open from trying again for 10 seconds.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cfg := testConfig("amqp://127.0.0.1:1/", "orders", "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable")

	err = New(cfg, lg).Run(ctx)
	if err == nil {
		t.Fatal("Run without PostgreSQL: expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "connect postgres") {
		t.Errorf("Run = %v, want an error containing %q", err, "connect postgres")
	}
}

func TestRunFailsWithoutRabbitMQ(t *testing.T) {
	lg, err := logger.NewSlogLogger(&syncBuffer{}, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	pgURL := postgresURL(t) // the kitchen reaches PostgreSQL first

	err = New(testConfig("amqp://127.0.0.1:1/", "orders", pgURL), lg).Run(context.Background())
	if err == nil {
		t.Fatal("Run without RabbitMQ: expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "dial rabbitmq") {
		t.Errorf("Run = %v, want an error containing %q", err, "dial rabbitmq")
	}
}

func TestRunMakesAFoodOrderedBeforeItStarted(t *testing.T) {
	pgURL := postgresURL(t)

	url := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, url)
	topo := rabbitmqtest.Topology(t, ch)

	// Publish a KitchenOrdered event before the kitchen app starts.
	orderID, lineItemID := uuid.New(), uuid.New()

	data := event.KitchenOrdered{
		OrderID:    orderID,
		LineItemID: lineItemID,
		ItemType:   "CROISSANT",
		Location:   "LOCATION_ATLANTA",
	}
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	err = ch.PublishWithContext(context.Background(), topo.Exchange, event.KitchenOrderKey, false, false,
		amqp.Publishing{ContentType: "application/json", Body: body})
	if err != nil {
		t.Fatalf("publish event: %v", err)
	}

	buf := &syncBuffer{}
	lg, err := logger.NewSlogLogger(buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- New(testConfig(url, topo.Exchange, pgURL), lg).Run(ctx)
	}()

	waitForLog(t, buf, runErr, "food ready")

	// The kitchen tells the counter: the event waits in the counter queue.
	var ready event.FoodReady
	if err = json.Unmarshal(rabbitmqtest.Receive(t, ch, topo.CounterQueue).Body, &ready); err != nil {
		t.Fatalf("decode FoodReady: %v", err)
	}
	if ready.OrderID != orderID {
		t.Errorf("FoodReady.OrderID = %s, want %s", ready.OrderID, orderID)
	}
	if ready.LineItemID != lineItemID {
		t.Errorf("FoodReady.LineItemID = %s, want %s", ready.LineItemID, lineItemID)
	}

	// The kitchen records the food before it tells the counter, so the row is there already.
	db, err := postgres.Open(context.Background(), pgURL, postgres.WithRetry(1, 0))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM kitchen.foods WHERE line_item_id = $1", lineItemID)
		_ = db.Close()
	})
	var itemType string
	err = db.QueryRowContext(context.Background(),
		"SELECT item_type FROM kitchen.foods WHERE line_item_id = $1", lineItemID).Scan(&itemType)
	if err != nil || itemType != "CROISSANT" {
		t.Errorf("kitchen.foods for the line item: %q, %v; want CROISSANT", itemType, err)
	}

	cancel()

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2 seconds")
	}

	logs := buf.String()
	if !strings.Contains(logs, "item=CROISSANT") {
		t.Errorf("Log does not contain 'item=CROISSANT':\n%s", logs)
	}
	if !strings.Contains(logs, "order_id="+orderID.String()) {
		t.Errorf("Log does not contain 'order_id="+orderID.String()+"':\n%s", logs)
	}
	if !strings.Contains(logs, "msg=bye") {
		t.Errorf("Log does not contain 'msg=bye':\n%s", logs)
	}
}
