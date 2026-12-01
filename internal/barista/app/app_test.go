package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/barista/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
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

func testConfig(url, exchange, queue string) *config.Config {
	return &config.Config{
		URL:      url,
		Exchange: exchange,
		Queue:    queue,
		BrewTime: 0,
	}
}

func TestRunFailsWithoutRabbitMQ(t *testing.T) {
	buf := &syncBuffer{}
	lg, err := logger.NewSlogLogger(buf, "debug")
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	cfg := testConfig("amqp://guest:guest@localhost:5673/", "test-exchange", "test-queue")
	err = New(cfg, lg).Run(context.Background())
	if err == nil {
		t.Fatalf("Expected error, but got nil")
	}
	if !strings.Contains(err.Error(), "connect rabbitmq") {
		t.Fatalf("Expected log containing 'connect rabbitmq', but got: %s", buf.String())
	}
}

func TestRunConsumesOrder(t *testing.T) {
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		t.Skip("RABBITMQ_TEST_URL not set, skipping test")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	suffix := time.Now().UnixNano()

	cfg := testConfig(url, fmt.Sprintf("test.orders.%d", suffix), fmt.Sprintf("test.barista.%d", suffix))
	conn, err := amqp.Dial(cfg.URL)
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

	t.Cleanup(func() {
		if _, err = ch.QueueDelete(cfg.Queue, false, false, false); err != nil {
			t.Logf("delete queue: %v", err)
		}
		if err = ch.ExchangeDelete(cfg.Exchange, false, false); err != nil {
			t.Logf("delete exchange: %v", err)
		}
	})

	buf := &syncBuffer{}
	lg, err := logger.NewSlogLogger(buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	runErr := make(chan error, 1)
	go func() {
		runErr <- New(cfg, lg).Run(ctx)
	}()

	waitForLog(t, buf, runErr, "waiting for orders")

	orderID := uuid.New()

	body, err := json.Marshal(event.BaristaOrdered{
		OrderID:    orderID,
		LineItemID: uuid.New(),
		ItemType:   "LATTE",
		Location:   "LOCATION_ATLANTA",
	})
	if err != nil {
		t.Fatalf("marshal order: %v", err)
	}

	err = ch.PublishWithContext(ctx, cfg.Exchange, event.BaristaOrderKey, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        body,
	})
	if err != nil {
		t.Fatalf("publish order: %v", err)
	}

	waitForLog(t, buf, runErr, "drink ready")

	cancel()

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after context cancellation")
	}

	logs := buf.String()
	for _, want := range []string{"item=LATTE", "shutting down", "msg=bye", "order_id=" + orderID.String()} {
		if !strings.Contains(logs, want) {
			t.Errorf("log does not contain %q:\n%s", want, logs)
		}
	}
}
