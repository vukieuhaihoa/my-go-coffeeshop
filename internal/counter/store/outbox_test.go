package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

// testExchange returns an exchange name that no one else uses, and deletes its outbox rows after the test.
// The counter running in Docker only sends the rows of its own exchange, so it never takes these.
func testExchange(t *testing.T, db *sql.DB) string {
	t.Helper()
	exchange := "test.outbox." + uuid.NewString()
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), "DELETE FROM counter.outbox WHERE exchange = $1", exchange); err != nil {
			t.Errorf("delete outbox rows of %s: %v", exchange, err)
		}
	})
	return exchange
}

// addMessage puts a message for exchange in the outbox and returns its ID.
func addMessage(t *testing.T, db *sql.DB, exchange, body string) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	_, err := db.ExecContext(context.Background(),
		"INSERT INTO counter.outbox (id, exchange, routing_key, body) VALUES ($1, $2, $3, $4)",
		id, exchange, "orders.barista", body)
	if err != nil {
		t.Fatalf("add message: %v", err)
	}
	return id
}

func TestSendPendingSendsTheOldestFirstAndMarksThemSent(t *testing.T) {
	db := openDB(t)
	exchange := testExchange(t, db)
	want := []uuid.UUID{
		addMessage(t, db, exchange, `{"n": 1}`),
		addMessage(t, db, exchange, `{"n": 2}`),
		addMessage(t, db, exchange, `{"n": 3}`),
	}
	outbox := NewOutbox(db, exchange)

	var got []uuid.UUID
	n, err := outbox.SendPending(context.Background(), 10, func(m Message) error {
		got = append(got, m.ID)
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("SendPending = %d, %v; want 3, nil", n, err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}

	// All three are marked sent: the next call finds nothing.
	n, err = outbox.SendPending(context.Background(), 10, func(m Message) error {
		t.Errorf("message %s sent again", m.ID)
		return nil
	})
	if err != nil || n != 0 {
		t.Errorf("second SendPending = %d, %v; want 0, nil", n, err)
	}
}

func TestSendPendingStopsAtTheFirstError(t *testing.T) {
	db := openDB(t)
	exchange := testExchange(t, db)
	addMessage(t, db, exchange, `{"n": 1}`)
	second := addMessage(t, db, exchange, `{"n": 2}`)
	outbox := NewOutbox(db, exchange)

	brokerDown := errors.New("rabbitmq: not connected")
	n, err := outbox.SendPending(context.Background(), 10, func(m Message) error {
		if m.ID == second {
			return brokerDown
		}
		return nil
	})
	if n != 1 || !errors.Is(err, brokerDown) {
		t.Fatalf("SendPending = %d, %v; want 1, %v", n, err, brokerDown)
	}

	// The first message is marked sent; the second waits for the next call.
	var got []uuid.UUID
	n, err = outbox.SendPending(context.Background(), 10, func(m Message) error {
		got = append(got, m.ID)
		return nil
	})
	if err != nil || n != 1 || !slices.Equal(got, []uuid.UUID{second}) {
		t.Errorf("second SendPending = %d, %v, sent %v; want 1, nil, [%s]", n, err, got, second)
	}
}

func TestSendPendingTakesOnlyTheMessagesOfItsExchange(t *testing.T) {
	db := openDB(t)
	mine, other := testExchange(t, db), testExchange(t, db)
	want := addMessage(t, db, mine, `{}`)
	addMessage(t, db, other, `{}`)

	var got []uuid.UUID
	n, err := NewOutbox(db, mine).SendPending(context.Background(), 10, func(m Message) error {
		got = append(got, m.ID)
		return nil
	})
	if err != nil || n != 1 || !slices.Equal(got, []uuid.UUID{want}) {
		t.Errorf("SendPending = %d, %v, sent %v; want 1, nil, [%s]", n, err, got, want)
	}
}

func TestTwoRelaysAtOnceSendEachMessageOnce(t *testing.T) {
	db := openDB(t)
	exchange := testExchange(t, db)
	for i := range 20 {
		addMessage(t, db, exchange, fmt.Sprintf(`{"n": %d}`, i))
	}
	outbox := NewOutbox(db, exchange)

	var (
		mu   sync.Mutex
		sent = make(map[uuid.UUID]int) // how many times each message was sent
	)
	send := func(m Message) error {
		time.Sleep(5 * time.Millisecond) // like waiting for RabbitMQ to confirm
		mu.Lock()
		defer mu.Unlock()
		sent[m.ID]++
		return nil
	}

	// Two relays, each taking up to 5 messages at a time, until it finds none.
	var g errgroup.Group
	for range 2 {
		g.Go(func() error {
			for {
				n, err := outbox.SendPending(context.Background(), 5, send)
				if err != nil || n == 0 {
					return err
				}
			}
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatalf("SendPending: %v", err)
	}

	if len(sent) != 20 {
		t.Errorf("sent %d different messages, want 20", len(sent))
	}
	for id, times := range sent {
		if times != 1 {
			t.Errorf("message %s sent %d times, want 1", id, times)
		}
	}
}
