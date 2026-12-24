package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// ErrNotConnected is returned by Publish while there is no connection to RabbitMQ.
var ErrNotConnected = errors.New("rabbitmq: not connected")

// Publisher publishes persistent JSON messages to one exchange, on the channel that Run lends it,
// and waits for RabbitMQ to confirm each one. Give its Session to Run. Publish is safe to call from many goroutines.
type Publisher struct {
	exchange string
	ready    chan struct{}
	once     sync.Once

	mu sync.Mutex
	ch *amqp.Channel // nil while there is no connection
}

// NewPublisher returns a Publisher for exchange. It cannot publish until Run calls its Session.
func NewPublisher(exchange string) *Publisher {
	return &Publisher{exchange: exchange, ready: make(chan struct{})}
}

// Ready is closed once the publisher has had a channel for the first time.
func (p *Publisher) Ready() <-chan struct{} {
	return p.ready
}

// Session puts ch in confirm mode, then lends it to Publish until ch closes or ctx is done. Pass it to Run.
func (p *Publisher) Session(ctx context.Context, ch *amqp.Channel) error {
	// Confirm mode: RabbitMQ answers every message once it has it.
	if err := ch.Confirm(false); err != nil {
		return fmt.Errorf("put the channel in confirm mode: %w", err)
	}

	closed := ch.NotifyClose(make(chan *amqp.Error, 1))
	p.setChannel(ch)
	defer p.setChannel(nil)
	p.once.Do(func() { close(p.ready) })

	select {
	case <-ctx.Done():
		return nil
	case err := <-closed:
		if err == nil { // closed on purpose: there is no error to wrap
			return errors.New("channel closed")
		}
		return fmt.Errorf("channel closed: %w", err)
	}
}

func (p *Publisher) setChannel(ch *amqp.Channel) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ch = ch
}

// Publish sends body to the exchange with routingKey, and waits until RabbitMQ confirms it has the message.
// While there is no connection, it fails at once with ErrNotConnected instead of waiting for one.
func (p *Publisher) Publish(ctx context.Context, routingKey string, body []byte) error {
	return p.PublishWithID(ctx, "", routingKey, body)
}

// PublishWithID is Publish with a message ID, sent in the MessageId property of the message.
// A message sent again keeps its ID, so whoever receives it can tell it has seen it before.
func (p *Publisher) PublishWithID(ctx context.Context, id, routingKey string, body []byte) error {
	p.mu.Lock()
	ch := p.ch
	p.mu.Unlock()
	if ch == nil {
		return ErrNotConnected
	}

	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx, p.exchange, routingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    id,
		Timestamp:    time.Now(),
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("publish to %s/%s: %w", p.exchange, routingKey, err)
	}

	// Wait for RabbitMQ's answer. Ack: it has the message, on disk for a persistent message in a durable queue.
	acked, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("wait for the confirm of %s/%s: %w", p.exchange, routingKey, err)
	}
	if !acked {
		return fmt.Errorf("publish to %s/%s: not confirmed by rabbitmq", p.exchange, routingKey)
	}
	return nil
}
