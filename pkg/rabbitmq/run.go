package rabbitmq

import (
	"context"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Session works with one channel until the channel closes or ctx is done.
type Session func(ctx context.Context, ch *amqp.Channel) error

// Run keeps a connection to RabbitMQ for as long as ctx lives. Each time it connects, it opens a
// channel, declares topo on it, and calls session.
//
// When the connection is lost, Run connects again (see Dial) and starts a new session.
// It returns nil once ctx is done. It returns an error if it cannot connect, or if session stops
// while the connection is still up: that is a bug or a setup problem, and connecting again would
// not help.
func Run(ctx context.Context, url string, topo Topology, session Session, opts ...Option) error {
	o := newOptions(opts)
	for {
		conn, err := dial(ctx, url, o)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if o.log != nil {
			o.log.Info("connected to rabbitmq")
		}

		err = serve(ctx, conn, topo, session)
		lost := conn.IsClosed()
		_ = conn.Close()

		if ctx.Err() != nil {
			return nil
		}
		if !lost {
			return err
		}
		if o.log != nil {
			o.log.Warn("lost the connection to rabbitmq, connecting again", "error", err)
		}
	}
}

func serve(ctx context.Context, conn *amqp.Connection, topo Topology, session Session) error {
	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}
	if err := topo.Declare(ch); err != nil {
		return err
	}
	return session(ctx, ch)
}
