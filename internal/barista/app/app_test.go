package app

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/barista/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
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

func testConfig(url, exchange string) *config.Config {
	cfg := &config.Config{}
	cfg.Name = "barista-test"
	cfg.URL = url
	cfg.Exchange = exchange
	cfg.ConnectAttempts = 1
	return cfg
}

func TestRunFailsWithoutRabbitMQ(t *testing.T) {
	lg, err := logger.NewSlogLogger(&syncBuffer{}, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	err = New(testConfig("amqp://127.0.0.1:1/", "orders"), lg).Run(context.Background())
	if err == nil {
		t.Fatal("Run without RabbitMQ: expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "dial rabbitmq") {
		t.Errorf("Run = %v, want an error containing %q", err, "dial rabbitmq")
	}
}

func TestRunMakesADrinkOrderedBeforeItStarted(t *testing.T) {
	url := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, url)
	topo := rabbitmqtest.Topology(t, ch)

	// Publish a BaristaOrdered event before the barista app starts.
	orderID, lineItemID := uuid.New(), uuid.New()

	data := event.BaristaOrdered{
		OrderID:    orderID,
		LineItemID: lineItemID,
		ItemType:   "LATTE",
		Location:   "LOCATION_ATLANTA",
	}
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	err = ch.PublishWithContext(context.Background(), topo.Exchange, event.BaristaOrderKey, false, false,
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
		runErr <- New(testConfig(url, topo.Exchange), lg).Run(ctx)
	}()

	waitForLog(t, buf, runErr, "drink ready")

	// The barista tells the counter: the event waits in the counter queue.
	var ready event.DrinkReady
	if err := json.Unmarshal(rabbitmqtest.Receive(t, ch, topo.CounterQueue).Body, &ready); err != nil {
		t.Fatalf("decode DrinkReady: %v", err)
	}
	if ready.OrderID != orderID {
		t.Errorf("DrinkReady.OrderID = %s, want %s", ready.OrderID, orderID)
	}
	if ready.LineItemID != lineItemID {
		t.Errorf("DrinkReady.LineItemID = %s, want %s", ready.LineItemID, lineItemID)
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
	if !strings.Contains(logs, "item=LATTE") {
		t.Errorf("Log does not contain 'item=LATTE':\n%s", logs)
	}
	if !strings.Contains(logs, "order_id="+orderID.String()) {
		t.Errorf("Log does not contain 'order_id="+orderID.String()+"':\n%s", logs)
	}
	if !strings.Contains(logs, "msg=bye") {
		t.Errorf("Log does not contain 'msg=bye':\n%s", logs)
	}
}
