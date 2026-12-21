// Package app wires the barista service: a worker that consumes order messages from RabbitMQ.
package app

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/barista/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/barista/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/barista/worker"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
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

// Run starts the barista service, connecting to PostgreSQL and RabbitMQ, and begins consuming messages from the barista queue.
// It handles graceful shutdown and logs any errors encountered during execution.
// Parameters:
//   - ctx: The context for managing cancellation and timeouts.
//
// Returns:
//   - An error if the service encounters issues during startup or execution.
func (app *App) Run(ctx context.Context) error {
	db, err := postgres.Open(ctx, app.cfg.Postgres.URL,
		postgres.WithMaxOpenConns(app.cfg.MaxOpenConns),
		postgres.WithLogger(app.log),
	)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			app.log.Error("close postgres connection", "error", cerr)
		}
	}()
	if err = store.Migrate(ctx, app.cfg.Postgres.URL, app.log); err != nil {
		return fmt.Errorf("migrate postgres: %w", err)
	}

	topo := rabbitmq.NewTopology(app.cfg.Exchange)
	pub := rabbitmq.NewPublisher(topo.Exchange)
	drinks := store.NewDrinks(db)
	b := worker.New(app.log, app.cfg.BrewTime, pub, drinks)

	app.log.Info("barista is starting", "queue", topo.BaristaQueue, "app", app.cfg.Name, "version", app.cfg.Version)

	// Two connections: one to publish, one to consume. If RabbitMQ slows down a publisher,
	// it does so on the publisher's own connection, and the consumer goes on acking.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		err := rabbitmq.Run(gctx, app.cfg.RabbitMQ.URL, topo,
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
		err := rabbitmq.Run(gctx, app.cfg.RabbitMQ.URL, topo,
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
