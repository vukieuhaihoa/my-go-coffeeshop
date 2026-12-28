package relay

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// fakeOutbox keeps the waiting messages in memory and works like the outbox table:
// the oldest first, a message leaves once send returns nil, and the first error stops the batch.
type fakeOutbox struct {
	mu      sync.Mutex
	waiting []store.Message
}

func (f *fakeOutbox) SendPending(_ context.Context, limit int, send func(store.Message) error) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sent := 0
	for sent < limit && len(f.waiting) > 0 {
		if err := send(f.waiting[0]); err != nil {
			return sent, err
		}
		f.waiting = f.waiting[1:]
		sent++
	}
	return sent, nil
}

var errNotConnected = errors.New("rabbitmq: not connected")

// spyPublisher remembers the IDs it published. While down, it fails like RabbitMQ that is not there.
type spyPublisher struct {
	mu       sync.Mutex
	down     bool
	attempts int
	ids      []string
}

func (s *spyPublisher) PublishWithID(_ context.Context, id, _ string, _ []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	if s.down {
		return errNotConnected
	}
	s.ids = append(s.ids, id)
	return nil
}

func (s *spyPublisher) setDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

func (s *spyPublisher) state() (attempts int, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts, slices.Clone(s.ids)
}

func newMessage() store.Message {
	return store.Message{ID: uuid.Must(uuid.NewV7()), RoutingKey: "orders.barista", Body: []byte(`{}`)}
}

// startRelay runs r until the returned stop is called, or until the test ends.
// stop waits for Run to return, and fails the test if Run returns an error or takes more than a second.
func startRelay(t *testing.T, r *Relay) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run = %v, want nil once ctx is done", err)
				}
			case <-time.After(time.Second):
				t.Error("Run did not return after ctx was canceled")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// waitUntil fails the test if ok does not become true within 2 seconds.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting after 2s: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func newLogger(t *testing.T, buf *bytes.Buffer) logger.Logger {
	t.Helper()
	lg, err := logger.NewSlogLogger(buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	return lg
}

func TestRunSendsWhatWaitsOldestFirst(t *testing.T) {
	m1, m2, m3 := newMessage(), newMessage(), newMessage()
	outbox := &fakeOutbox{waiting: []store.Message{m1, m2, m3}}
	pub := &spyPublisher{}
	var buf bytes.Buffer
	startRelay(t, New(outbox, pub, newLogger(t, &buf), 10*time.Millisecond))

	want := []string{m1.ID.String(), m2.ID.String(), m3.ID.String()}
	waitUntil(t, "3 messages published", func() bool {
		_, ids := pub.state()
		return slices.Equal(ids, want)
	})
}

func TestRunTriesAgainUntilRabbitMQIsBack(t *testing.T) {
	m := newMessage()
	outbox := &fakeOutbox{waiting: []store.Message{m}}
	pub := &spyPublisher{down: true}
	var buf bytes.Buffer
	stop := startRelay(t, New(outbox, pub, newLogger(t, &buf), 10*time.Millisecond))

	waitUntil(t, "3 failed attempts", func() bool {
		attempts, _ := pub.state()
		return attempts >= 3
	})
	pub.setDown(false)
	waitUntil(t, "the message published", func() bool {
		_, ids := pub.state()
		return slices.Equal(ids, []string{m.ID.String()})
	})
	stop() // the relay writes no more logs: buf is safe to read

	logs := buf.String()
	for _, want := range []string{"cannot send the outbox", "sending the outbox again"} {
		if got := strings.Count(logs, want); got != 1 {
			t.Errorf("%q logged %d times, want once:\n%s", want, got, logs)
		}
	}
}
