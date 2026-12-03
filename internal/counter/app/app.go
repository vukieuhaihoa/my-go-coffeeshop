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
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/publisher"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/store"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/grpcserver"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"

	amqp "github.com/rabbitmq/amqp091-go"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

const (
	shutdownTimeout = 5 * time.Second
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
	// ------------- setup RabbitMQ connection -------------
	props := amqp.NewConnectionProperties()
	props.SetClientConnectionName(app.cfg.Name)
	conn, err := amqp.DialConfig(app.cfg.RabbitMQ.URL, amqp.Config{Properties: props})
	if err != nil {
		return fmt.Errorf("connect rabbitmq: %w", err)
	}
	defer func() {
		if cerr := conn.Close(); cerr != nil && !errors.Is(cerr, amqp.ErrClosed) {
			app.log.Error("close rabbitmq connection", "error", cerr)
		}
	}()
	connClosed := conn.NotifyClose(make(chan *amqp.Error, 1))

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}
	chClosed := ch.NotifyClose(make(chan *amqp.Error, 1))

	pub, err := publisher.New(ch, app.cfg.Exchange)
	if err != nil {
		return fmt.Errorf("create publisher: %w", err)
	}
	// ------------- end of setup RabbitMQ connection -------------

	// ------------- setup database connection -------------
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
	// ------------- end of setup database connection -------------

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

	// ------------- setup gRPC server -------------
	srv := grpcserver.New(app.log)
	counterv1.RegisterCounterServiceServer(srv, grpcapi.NewServer(menu.NewClient(productConn), store.NewOrders(db), pub, app.log))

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
	// ------------- run gRPC server -------------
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

	// ------------- monitor RabbitMQ connection and channel -------------
	g.Go(func() error {
		select {
		case <-gctx.Done():
			return nil
		case amqpErr := <-connClosed:
			return fmt.Errorf("rabbitmq connection closed: %w", amqpErr)
		case amqpErr := <-chClosed:
			return fmt.Errorf("rabbitmq channel closed: %w", amqpErr)
		}
	})
	// ------------- end of monitor RabbitMQ connection and channel -------------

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
