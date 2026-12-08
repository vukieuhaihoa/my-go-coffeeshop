package rabbitmq_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"
)

// publish sends body to the barista queue of topo, on ch.
func publish(t *testing.T, ch *amqp.Channel, topo rabbitmq.Topology, body string) {
	t.Helper()
	err := ch.PublishWithContext(context.Background(), topo.Exchange, event.BaristaOrderKey, false, false,
		amqp.Publishing{Body: []byte(body)})
	if err != nil {
		t.Fatalf("publish %q: %v", body, err)
	}
}

// startConsumer runs a consumer of the barista queue of topo until the test calls the returned stop.
// stop waits for Run to return and gives its error.
func startConsumer(t *testing.T, url string, topo rabbitmq.Topology, handle rabbitmq.Handler, log logger.Logger) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- rabbitmq.Run(ctx, url, topo, rabbitmq.Consume(topo.BaristaQueue, "test", handle, log))
	}()
	return func() error {
		cancel()
		select {
		case err := <-runErr:
			return err
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after ctx was canceled")
			return nil
		}
	}
}

func TestConsumeAcksGoodMessagesAndDropsBadOnes(t *testing.T) {
	url := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, url)
	topo := rabbitmqtest.Topology(t, ch)
	publish(t, ch, topo, "LATTE")
	publish(t, ch, topo, "not json")

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	handled := make(chan string, 2)
	stop := startConsumer(t, url, topo, func(_ context.Context, body []byte) error {
		handled <- string(body)
		if string(body) == "not json" {
			return errors.New("bad message")
		}
		return nil
	}, lg)

	for range 2 {
		select {
		case <-handled:
		case <-time.After(3 * time.Second):
			t.Fatal("the consumer did not get both messages")
		}
	}
	if err = stop(); err != nil {
		t.Errorf("Run = %v, want nil once ctx is done", err)
	}

	// Both messages are settled: nothing is left in the queue, nothing is waiting for an ack.
	q, err := ch.QueueDeclarePassive(topo.BaristaQueue, true, false, false, false, nil)
	if err != nil {
		t.Fatalf("inspect queue: %v", err)
	}
	if q.Messages != 0 {
		t.Errorf("queue has %d messages, want 0", q.Messages)
	}
	if !strings.Contains(buf.String(), "drop bad message") {
		t.Errorf("log does not contain %q:\n%s", "drop bad message", buf.String())
	}
}

func TestConsumePutsTheMessageBackWhenStopping(t *testing.T) {
	url := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, url)
	topo := rabbitmqtest.Topology(t, ch)
	publish(t, ch, topo, "LATTE")

	lg, err := logger.NewSlogLogger(&bytes.Buffer{}, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	// The handler is busy until ctx is done, like a barista still making the drink at closing time.
	started := make(chan struct{})
	stop := startConsumer(t, url, topo, func(ctx context.Context, _ []byte) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, lg)

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the consumer never got the message")
	}
	if err = stop(); err != nil {
		t.Errorf("Run = %v, want nil once ctx is done", err)
	}

	d := rabbitmqtest.Receive(t, ch, topo.BaristaQueue)
	if string(d.Body) != "LATTE" {
		t.Errorf("got %q, want %q", d.Body, "LATTE")
	}
	if !d.Redelivered {
		t.Error("the message is not marked redelivered")
	}
}
