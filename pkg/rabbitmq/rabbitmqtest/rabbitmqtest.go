// Package rabbitmqtest helps tests that need a real RabbitMQ, the way net/http/httptest helps HTTP tests.
// Only test files import it.
package rabbitmqtest

import (
	"fmt"
	"os"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
)

// URL returns RABBITMQ_TEST_URL, or skips the test when it is not set.
func URL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		t.Skip("RABBITMQ_TEST_URL not set, skipping test")
	}
	return url
}

// Channel opens a connection to url and a channel on it. Both are closed when the test ends.
func Channel(t *testing.T, url string) *amqp.Channel {
	t.Helper()
	conn, err := amqp.Dial(url)
	if err != nil {
		t.Fatalf("connect to RabbitMQ: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("open channel: %v", err)
	}
	return ch
}

// Topology returns a topology that no other test uses, already declared on ch.
// Its queues and exchange are deleted when the test ends.
func Topology(t *testing.T, ch *amqp.Channel) rabbitmq.Topology {
	t.Helper()
	topo := rabbitmq.NewTopology(fmt.Sprintf("test.orders.%d", time.Now().UnixNano()))
	if err := topo.Declare(ch); err != nil {
		t.Fatalf("declare topology: %v", err)
	}
	t.Cleanup(func() {
		for _, q := range []string{topo.BaristaQueue, topo.KitchenQueue, topo.CounterQueue} {
			if _, err := ch.QueueDelete(q, false, false, false); err != nil {
				t.Errorf("delete queue %q: %v", q, err)
			}
		}
		if err := ch.ExchangeDelete(topo.Exchange, false, false); err != nil {
			t.Errorf("delete exchange %q: %v", topo.Exchange, err)
		}
	})
	return topo
}

// Receive takes the next message from queue, waiting up to 3 seconds for one to arrive.
func Receive(t *testing.T, ch *amqp.Channel, queue string) amqp.Delivery {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		d, ok, err := ch.Get(queue, true)
		if err != nil {
			t.Fatalf("get from %q: %v", queue, err)
		}
		if ok {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("no message in %q after 3s", queue)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
