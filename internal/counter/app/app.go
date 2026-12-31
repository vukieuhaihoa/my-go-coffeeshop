// Package app contains the application logic for the counter service.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/reflection"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/counter/config"
	counterv1 "github.com/vukieuhaihoa/my-go-coffeeshop/gen/go/coffeeshop/counter/v1"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/grpcapi"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/menu"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/relay"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/tracker"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/grpcserver"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/rabbitmq"

	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

const (
	// shutdownTimeout is the maximum time to wait for the gRPC server to gracefully stop.
	shutdownTimeout = 5 * time.Second

	// consumerTag is the tag used for the RabbitMQ consumer.
	consumerTag = "counter"

	// relayInterval is how often the relay looks in the outbox for events to send.
	relayInterval = 200 * time.Millisecond
)

// App represents the main application for the counter service.
type App struct {
	cfg *config.Config
	log logger.Logger
}

// New creates a new instance of the App with the provided configuration and logger.
// Parameters:
//   - cfg: The configuration for the counter service.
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

// Run starts the counter service.
// Parameters:
//   - ctx: The context for the operation.
//   - lis: The listener for the gRPC server.
//
// Returns:
//   - An error if the service fails to start or run.
func (app *App) Run(ctx context.Context, lis net.Listener) error {
	// ------------- setup database connection and migrate -------------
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
	app.log.Info("connected to postgres", "max_open_conns", app.cfg.MaxOpenConns)
	if err = store.Migrate(ctx, app.cfg.Postgres.URL, app.log); err != nil {
		return fmt.Errorf("migrate postgres: %w", err)
	}
	app.log.Info("database migrated")

	// Save puts the events of an order in the outbox, in the same transaction as the order.
	topo := rabbitmq.NewTopology(app.cfg.Exchange)
	orders := store.NewOrders(db, topo.Exchange)
	track := tracker.New(orders, app.log)
	// ------------- end of setup database connection and migrate -------------

	// ------------- setup gRPC client for product service -------------
	productConn, err := grpc.NewClient(app.cfg.ProductAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("create product client: %w", err)
	}
	defer func() {
		if cerr := productConn.Close(); cerr != nil {
			app.log.Error("failed to close gRPC connection", "upstream", "product", "error", cerr)
		}
	}()
	// ------------- end of setup gRPC client for product service -------------

	// ------------- setup RabbitMQ publisher -------------
	pub := rabbitmq.NewPublisher(topo.Exchange)
	rel := relay.New(store.NewOutbox(db, topo.Exchange), pub, app.log, relayInterval)
	// ------------- end of setup RabbitMQ publisher -------------

	// ------------- setup gRPC server -------------
	srv := grpcserver.New(app.log)
	counterv1.RegisterCounterServiceServer(
		srv,
		grpcapi.NewServer(menu.NewClient(productConn),
			orders,
			app.log),
	)

	// ① Health: cho người khác hỏi "còn làm việc được không?"
	hs := health.NewServer()
	healthpb.RegisterHealthServer(srv, hs)
	hs.SetServingStatus(
		counterv1.CounterService_ServiceDesc.ServiceName,
		healthpb.HealthCheckResponse_SERVING,
	)

	// ② Reflection: cho người khác hỏi "có những API nào?"
	reflection.Register(srv)
	// ------------- end of setup gRPC server -------------

	g, gctx := errgroup.WithContext(ctx)
	// ------------- run RabbitMQ publisher -------------
	// RabbitMQ: connect, and connect again whenever the connection is lost.
	g.Go(func() error {
		err := rabbitmq.Run(gctx, app.cfg.RabbitMQ.URL, topo, pub.Session,
			rabbitmq.WithName(app.cfg.Name+" (publish)"),
			rabbitmq.WithAttempts(app.cfg.ConnectAttempts),
			rabbitmq.WithLogger(app.log),
		)
		if err != nil {
			return fmt.Errorf("rabbitmq publisher: %w", err)
		}
		return nil
	})
	// ------------- end of run RabbitMQ publisher -------------

	// ------------- run RabbitMQ consumer -------------
	g.Go(func() error {
		err := rabbitmq.Run(gctx, app.cfg.RabbitMQ.URL, topo,
			rabbitmq.Consume(topo.CounterQueue, consumerTag, track.ItemReady, app.log),
			rabbitmq.WithName(app.cfg.Name+" (consume)"),
			rabbitmq.WithAttempts(app.cfg.ConnectAttempts),
			rabbitmq.WithLogger(app.log),
		)
		if err != nil {
			return fmt.Errorf("rabbitmq consumer: %w", err)
		}
		return nil
	})
	// ------------- end of run RabbitMQ consumer -------------

	// ------------- run the outbox relay -------------
	// It sends the events of the orders to RabbitMQ, and keeps trying while RabbitMQ is down.
	g.Go(func() error {
		return rel.Run(gctx)
	})
	// ------------- end of run the outbox relay -------------

	// ------------- run gRPC server -------------
	// Orders are taken even while RabbitMQ is down: their events wait in the outbox.
	g.Go(func() error {
		app.log.Info("gRPC server is listening",
			"address", lis.Addr().String(),
			"app", app.cfg.Name,
			"version", app.cfg.Version,
		)
		if err := srv.Serve(lis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			return fmt.Errorf("gRPC server serve: %w", err)
		}
		return nil
	})
	// ------------- end of run gRPC server -------------

	// ------------- graceful shutdown -------------
	g.Go(func() error {
		<-gctx.Done()
		app.log.Info("shutting down", "reason", context.Cause(gctx))

		hs.Shutdown()
		return grpcserver.GracefulStop(srv, shutdownTimeout)
	})
	// ------------- end of graceful shutdown -------------

	if err := g.Wait(); err != nil {
		return fmt.Errorf("application run: %w", err)
	}

	app.log.Info("bye")
	return nil
}
