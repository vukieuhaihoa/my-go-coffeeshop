// Package relay sends the events that wait in the outbox of the counter to RabbitMQ.
package relay

import (
	"context"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// batchSize is the most messages the relay takes from the outbox at once.
const batchSize = 100

// Outbox holds the events waiting to be sent.
type Outbox interface {
	// SendPending passes the oldest messages not sent yet to send, at most limit of them, and marks each
	// one sent once send returns nil. It stops at the first error of send, and returns it.
	SendPending(ctx context.Context, limit int, send func(store.Message) error) (int, error)
}

// Publisher publishes one message with its ID, and returns once RabbitMQ has it.
type Publisher interface {
	PublishWithID(ctx context.Context, id, routingKey string, body []byte) error
}

// Relay moves the events from the outbox to RabbitMQ.
type Relay struct {
	outbox   Outbox
	pub      Publisher
	log      logger.Logger
	interval time.Duration
}

// New returns a relay that looks in outbox every interval, and publishes what it finds with pub.
func New(outbox Outbox, pub Publisher, log logger.Logger, interval time.Duration) *Relay {
	return &Relay{outbox: outbox, pub: pub, log: log, interval: interval}
}

// Run sends the events of the outbox until ctx is done: it sends everything that waits,
// then waits interval, and starts again. It never gives up: while RabbitMQ or the database is down,
// the events stay in the outbox and the next round tries again. It returns nil once ctx is done.
func (r *Relay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	failing := false
	for {
		err := r.sendAll(ctx)
		if ctx.Err() != nil {
			return nil
		}

		// Log only when things change: a failing RabbitMQ would otherwise write a line every round.
		switch {
		case err != nil && !failing:
			r.log.Warn("cannot send the outbox, trying again", "every", r.interval, "error", err)
			failing = true
		case err == nil && failing:
			r.log.Info("sending the outbox again")
			failing = false
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// sendAll sends batch after batch, until the outbox has nothing more to send or a batch fails.
func (r *Relay) sendAll(ctx context.Context) error {
	for {
		n, err := r.outbox.SendPending(ctx, batchSize, func(m store.Message) error {
			return r.pub.PublishWithID(ctx, m.ID.String(), m.RoutingKey, m.Body)
		})
		if n > 0 {
			r.log.Info("events sent", "count", n)
		}
		if err != nil || n < batchSize {
			return err
		}
	}
}
