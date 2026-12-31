package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
)

// Message is an event waiting in the outbox.
type Message struct {
	ID         uuid.UUID
	RoutingKey string
	Body       []byte
}

// Outbox hands the events that wait for one exchange to whoever sends them, and marks them sent.
type Outbox struct {
	db       *sql.DB
	exchange string
}

// NewOutbox returns the outbox of the events that go to exchange.
func NewOutbox(db *sql.DB, exchange string) *Outbox {
	return &Outbox{db: db, exchange: exchange}
}

const (
	// SKIP LOCKED: rows that another transaction has locked are skipped, not waited for.
	// Two relays working at once each take different rows.
	selectUnsent = `
SELECT id, routing_key, body
FROM counter.outbox
WHERE exchange = $1 AND sent_at IS NULL
ORDER BY id
LIMIT $2
FOR UPDATE SKIP LOCKED`

	markSent = `
UPDATE counter.outbox
SET sent_at = now()
WHERE id = $1`
)

// SendPending passes the oldest messages not sent yet to send, at most limit of them, one at a time.
// It marks a message sent once send returns nil, and stops at the first error: the rest wait for the
// next call. It returns how many messages were sent, and the error of send, if any.
//
// It works in one transaction: the rows it took stay locked until it ends, and a SendPending running
// at the same time skips them. If the transaction cannot commit, the marks are lost and the messages
// are sent again later: a message may arrive twice, but never zero times.
func (o *Outbox) SendPending(ctx context.Context, limit int, send func(Message) error) (int, error) {
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin transaction: %w", err)
	}

	// After Commit, Rollback does nothing and returns sql.ErrTxDone.
	defer func() { _ = tx.Rollback() }()

	msgs, err := unsent(ctx, tx, o.exchange, limit)
	if err != nil {
		return 0, err
	}

	sent := 0
	var sendErr error
	for _, m := range msgs {
		if sendErr = send(m); sendErr != nil {
			break
		}
		if _, err := tx.ExecContext(ctx, markSent, m.ID); err != nil {
			return 0, fmt.Errorf("mark message %s sent: %w", m.ID, err)
		}
		sent++
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return sent, sendErr
}

// unsent reads the messages for exchange that are not sent yet, the oldest first, and locks their rows.
// It reads them all before returning: the transaction cannot run another statement while rows are open.
func unsent(ctx context.Context, tx *sql.Tx, exchange string, limit int) ([]Message, error) {
	rows, err := tx.QueryContext(ctx, selectUnsent, exchange, limit)
	if err != nil {
		return nil, fmt.Errorf("select unsent messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var msgs []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.RoutingKey, &m.Body); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read unsent messages: %w", err)
	}
	return msgs, nil
}
