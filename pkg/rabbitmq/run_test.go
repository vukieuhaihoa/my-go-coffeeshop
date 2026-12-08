package rabbitmq_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq/rabbitmqtest"
)

// cutter passes TCP connections through to RabbitMQ. cut closes all of them at once:
// to the client and to RabbitMQ it looks like the network failed.
type cutter struct {
	url    string // the RabbitMQ URL, pointing at the cutter
	target string

	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func newCutter(t *testing.T, rabbitURL string) *cutter {
	t.Helper()
	u, err := url.Parse(rabbitURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rabbitURL, err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	c := &cutter{target: u.Host, ln: ln}
	u.Host = ln.Addr().String()
	c.url = u.String()

	go c.serve()
	t.Cleanup(func() {
		_ = ln.Close()
		c.cut()
	})
	return c
}

func (c *cutter) serve() {
	for {
		in, err := c.ln.Accept()
		if err != nil {
			return // the listener is closed
		}
		out, err := net.Dial("tcp", c.target)
		if err != nil {
			_ = in.Close()
			continue
		}
		c.mu.Lock()
		c.conns = append(c.conns, in, out)
		c.mu.Unlock()

		go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
		go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
	}
}

func (c *cutter) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		_ = conn.Close()
	}
	c.conns = nil
}

// publishSoon publishes body, trying again every 10ms for up to 3s while there is no connection.
func publishSoon(t *testing.T, pub *rabbitmq.Publisher, body string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := pub.Publish(context.Background(), event.BaristaOrderKey, []byte(body))
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("publish %q: %v", body, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitFor fails the test if nothing arrives on c within 3 seconds.
func waitFor(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatalf("no %s after 3s", what)
	}
}

func TestPublishWithoutConnection(t *testing.T) {
	err := rabbitmq.NewPublisher("orders").Publish(context.Background(), event.BaristaOrderKey, []byte("{}"))
	if !errors.Is(err, rabbitmq.ErrNotConnected) {
		t.Errorf("Publish before Run: error = %v, want ErrNotConnected", err)
	}
}

func TestRunConnectsAgainAfterTheNetworkFails(t *testing.T) {
	rabbitURL := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, rabbitURL)
	topo := rabbitmqtest.Topology(t, ch)
	cut := newCutter(t, rabbitURL)

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	pub := rabbitmq.NewPublisher(topo.Exchange)
	// A Session is just a function, so the test can wrap it to see each new session start.
	sessions := make(chan struct{}, 10)
	session := func(ctx context.Context, ch *amqp.Channel) error {
		sessions <- struct{}{}
		return pub.Session(ctx, ch)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- rabbitmq.Run(ctx, cut.url, topo, session,
			rabbitmq.WithBackoff(10*time.Millisecond, 100*time.Millisecond), rabbitmq.WithLogger(lg))
	}()

	waitFor(t, sessions, "first session")
	publishSoon(t, pub, "first")
	if d := rabbitmqtest.Receive(t, ch, topo.BaristaQueue); string(d.Body) != "first" {
		t.Errorf("got %q, want %q", d.Body, "first")
	}

	cut.cut()
	waitFor(t, sessions, "second session")
	publishSoon(t, pub, "second")
	if d := rabbitmqtest.Receive(t, ch, topo.BaristaQueue); string(d.Body) != "second" {
		t.Errorf("got %q, want %q", d.Body, "second")
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Errorf("Run = %v, want nil once ctx is done", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx was canceled")
	}

	logs := buf.String()
	if count := strings.Count(logs, "connected to rabbitmq"); count != 2 {
		t.Errorf("expected 2 log entries about connecting to rabbitmq, got %d:\n%s", count, logs)
	}
	if !strings.Contains(logs, "lost the connection to rabbitmq") {
		t.Errorf("expected log entry about losing the connection to rabbitmq, got:\n%s", logs)
	}
}

func TestRunStopsOnASetupError(t *testing.T) {
	rabbitURL := rabbitmqtest.URL(t)
	ch := rabbitmqtest.Channel(t, rabbitURL)

	exchange := fmt.Sprintf("test.fanout.%d", time.Now().UnixNano())
	if err := ch.ExchangeDeclare(exchange, amqp.ExchangeFanout, true, false, false, false, nil); err != nil {
		t.Fatalf("declare fanout exchange: %v", err)
	}
	t.Cleanup(func() { _ = ch.ExchangeDelete(exchange, false, false) })

	// Connecting again would meet the same fanout exchange: Run must give up at once.
	start := time.Now()
	err := rabbitmq.Run(context.Background(), rabbitURL, rabbitmq.NewTopology(exchange), rabbitmq.NewPublisher(exchange).Session)
	if err == nil {
		t.Fatal("Run over a fanout exchange: expected an error, got nil")
	}
	t.Logf("Run: %v", err)
	if duration := time.Since(start); duration >= 1*time.Second {
		t.Errorf("expected Run to return in less than 1 second, got %v", duration)
	}
}
