// Package app wires the barista service: a worker that consumes order messages from RabbitMQ.
package app

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/barista/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/barista/worker"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"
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

// Run starts the barista service: it makes the drinks ordered through RabbitMQ until ctx is done.
// If the connection to RabbitMQ is lost, it connects again and goes on.
// Parameters:
//   - ctx: The context for the operation.
//
// Returns:
//   - An error if the service cannot connect to RabbitMQ, or fails while connected.
func (app *App) Run(ctx context.Context) error {
	topo := rabbitmq.NewTopology(app.cfg.Exchange)
	pub := rabbitmq.NewPublisher(topo.Exchange)
	b := worker.New(app.log, app.cfg.BrewTime, pub)

	app.log.Info("barista is starting", "queue", topo.BaristaQueue, "app", app.cfg.Name, "version", app.cfg.Version)

	// Two connections: one to publish, one to consume. If RabbitMQ slows down a publisher,
	// it does so on the publisher's own connection, and the consumer goes on acking.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		err := rabbitmq.Run(gctx, app.cfg.URL, topo,
			pub.Session,
			rabbitmq.WithName(app.cfg.Name+" (publish)"),
			rabbitmq.WithAttempts(app.cfg.ConnectAttempts),
			rabbitmq.WithLogger(app.log),
		)
		if err != nil {
			return fmt.Errorf("rabbitmq publisher: %w", err)
		}
		return nil
	})

	g.Go(func() error {
		err := rabbitmq.Run(gctx, app.cfg.URL, topo,
			rabbitmq.Consume(topo.BaristaQueue, consumerTag, b.Handle, app.log),
			rabbitmq.WithName(app.cfg.Name+" (consume)"),
			rabbitmq.WithAttempts(app.cfg.ConnectAttempts),
			rabbitmq.WithLogger(app.log),
		)
		if err != nil {
			return fmt.Errorf("rabbitmq consumer: %w", err)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return fmt.Errorf("barista run: %w", err)
	}

	app.log.Info("bye")
	return nil
}
