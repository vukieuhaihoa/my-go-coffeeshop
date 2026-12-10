// Package app wires the barista service: a worker that consumes order messages from RabbitMQ.
package app

import (
	"context"
	"fmt"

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
	b := worker.New(app.log, app.cfg.BrewTime)

	app.log.Info("barista is starting", "queue", topo.BaristaQueue, "app", app.cfg.Name, "version", app.cfg.Version)
	err := rabbitmq.Run(ctx, app.cfg.URL, topo,
		rabbitmq.Consume(topo.BaristaQueue, consumerTag, b.Handle, app.log),
		rabbitmq.WithName(app.cfg.Name),
		rabbitmq.WithAttempts(app.cfg.ConnectAttempts),
		rabbitmq.WithLogger(app.log),
	)
	if err != nil {
		return fmt.Errorf("barista run: %w", err)
	}

	app.log.Info("bye")
	return nil
}
