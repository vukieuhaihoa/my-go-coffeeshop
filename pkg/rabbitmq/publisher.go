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

// Publisher publishes persistent JSON messages to one exchange, on the channel that Run lends it.
// Give its Session to Run. Publish is safe to call from many goroutines.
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

// Session lends ch to Publish until ch closes or ctx is done. Pass it to Run.
func (p *Publisher) Session(ctx context.Context, ch *amqp.Channel) error {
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

// Publish sends body to the exchange with routingKey. While there is no connection,
// it fails at once with ErrNotConnected instead of waiting for one.
func (p *Publisher) Publish(ctx context.Context, routingKey string, body []byte) error {
	p.mu.Lock()
	ch := p.ch
	p.mu.Unlock()
	if ch == nil {
		return ErrNotConnected
	}

	err := ch.PublishWithContext(ctx, p.exchange, routingKey, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Timestamp:    time.Now(),
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("publish to %s/%s: %w", p.exchange, routingKey, err)
	}
	return nil
}
