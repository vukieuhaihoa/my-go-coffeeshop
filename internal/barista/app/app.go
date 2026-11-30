// Package app wires the barista service: a worker that consumes order messages from RabbitMQ.
package app

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/barista/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/barista/worker"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"

	amqp "github.com/rabbitmq/amqp091-go"
)

const consumerTag = "barista"

// App is the barista service. Create it with New and start it with Run.
type App struct {
	cfg *config.Config
	log logger.Logger
}

// New creates a new instance of the App with the provided configuration and logger.
// Parameters:
//   - cfg: The configuration for the barista service.
//   - log: The logger to be used for logging within the application.
//
// Returns:
//   - A pointer to an App instance.
func New(cfg *config.Config, log logger.Logger) *App {
	return &App{
		cfg: cfg,
		log: log,
	}
}

// Run starts the barista service.
// It connects to RabbitMQ, sets up the necessary exchange and queue, and starts consuming order messages.
// Parameters:
//   - ctx: The context for the operation.
//
// Returns:
//   - An error if the service fails to start or run.
func (app *App) Run(ctx context.Context) error {
	props := amqp.NewConnectionProperties()
	props.SetClientConnectionName(app.cfg.Name)
	conn, err := amqp.DialConfig(app.cfg.URL, amqp.Config{Properties: props})
	if err != nil {
		return fmt.Errorf("connect rabbitmq: %w", err)
	}
	defer func() {
		if cerr := conn.Close(); cerr != nil && !errors.Is(cerr, amqp.ErrClosed) {
			app.log.Error("close rabbitmq connection", "error", cerr)
		}
	}()

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}
	if err = prepare(ch, app.cfg.Exchange, app.cfg.Queue); err != nil {
		return err
	}
	deliveries, err := ch.Consume(app.cfg.Queue, consumerTag, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume %q: %w", app.cfg.Queue, err)
	}

	b := worker.New(app.log, app.cfg.BrewTime)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		app.log.Info("waiting for orders", "queue", app.cfg.Queue, "app", app.cfg.Name, "version", app.cfg.Version)

		for d := range deliveries {
			app.log.Info("order received", "redelivered", d.Redelivered)
			if err := b.Handle(d.Body); err != nil {
				app.log.Error("drop bad message", "error", err)
				if err := d.Nack(false, false); err != nil {
					return fmt.Errorf("nack: %w", err)
				}
				continue
			}
			if err := d.Ack(false); err != nil {
				return fmt.Errorf("ack: %w", err)
			}
		}

		if gctx.Err() == nil {
			return errors.New("rabbitmq: delivery channel closed")
		}
		return nil
	})

	g.Go(func() error {
		<-gctx.Done()
		app.log.Info("shutting down", "reason", context.Cause(gctx))
		if err := ch.Cancel(consumerTag, false); err != nil && !errors.Is(err, amqp.ErrClosed) {
			return fmt.Errorf("cancel consumer: %w", err)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return fmt.Errorf("barista run: %w", err)
	}

	app.log.Info("bye")

	return nil
}

// prepare declares the exchange, the queue and the binding between them, then limits ch to one
// unacknowledged message: a barista finishes the current drink before taking the next order.
func prepare(ch *amqp.Channel, exchange, queue string) error {
	if err := ch.ExchangeDeclare(exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange %q: %w", exchange, err)
	}
	if _, err := ch.QueueDeclare(queue, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue %q: %w", queue, err)
	}
	if err := ch.QueueBind(queue, event.BaristaOrderKey, exchange, false, nil); err != nil {
		return fmt.Errorf("bind queue %q: %w", queue, err)
	}
	if err := ch.Qos(1, 0, false); err != nil {
		return fmt.Errorf("set qos: %w", err)
	}
	return nil
}
