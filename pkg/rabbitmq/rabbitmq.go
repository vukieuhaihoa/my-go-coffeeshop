// Package rabbitmq holds what every service needs to work with RabbitMQ: a connection that comes
// back after RabbitMQ restarts, the exchange and queues the services share, a publisher and a consumer.
package rabbitmq

import (
	"context"
	"fmt"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"

	amqp "github.com/rabbitmq/amqp091-go"
)

// dialTimeout bounds one attempt to connect, handshake included.
const dialTimeout = 2 * time.Second

type options struct {
	name          string
	attempts      int
	retryDelay    time.Duration
	maxRetryDelay time.Duration
	log           logger.Logger
}

// Option changes how Dial and Run connect.
type Option func(*options)

// WithName names the connection, so that the management UI shows which service opened it.
func WithName(name string) Option {
	return func(o *options) { o.name = name }
}

// WithAttempts makes Dial try up to n times before it gives up.
func WithAttempts(n int) Option {
	return func(o *options) { o.attempts = n }
}

// WithBackoff makes Dial wait first after the first failure, then twice as long after each new
// failure, but never longer than maxDelay.
func WithBackoff(first, maxDelay time.Duration) Option {
	return func(o *options) {
		o.retryDelay = first
		o.maxRetryDelay = maxDelay
	}
}

// WithLogger makes Dial log every failed attempt, and Run every lost connection.
func WithLogger(log logger.Logger) Option {
	return func(o *options) { o.log = log }
}

func newOptions(opts []Option) options {
	o := options{
		attempts:      10,
		retryDelay:    500 * time.Millisecond,
		maxRetryDelay: 5 * time.Second,
	}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// Dial connects to RabbitMQ at url. While RabbitMQ does not answer, it tries again, waiting longer
// after each failure. It gives up after the last attempt, or as soon as ctx is done.
func Dial(ctx context.Context, url string, opts ...Option) (*amqp.Connection, error) {
	return dial(ctx, url, newOptions(opts))
}

func dial(ctx context.Context, url string, o options) (*amqp.Connection, error) {
	props := amqp.NewConnectionProperties()
	if o.name != "" {
		props.SetClientConnectionName(o.name)
	}
	cfg := amqp.Config{Properties: props, Dial: amqp.DefaultDial(dialTimeout)}

	delay := o.retryDelay
	for attempt := 1; ; attempt++ {
		conn, err := amqp.DialConfig(url, cfg)
		if err == nil {
			return conn, nil
		}

		if attempt >= o.attempts {
			return nil, fmt.Errorf("dial rabbitmq: %w", err)
		}

		if o.log != nil {
			o.log.Warn("rabbitmq is not ready", "attempt", attempt, "retry_in", delay, "error", err)
		}
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, fmt.Errorf("dial rabbitmq: %w", ctx.Err())
		}
		delay = min(delay*2, o.maxRetryDelay)
	}
}
