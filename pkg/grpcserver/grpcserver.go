// Package grpcserver builds the gRPC servers shared by every service: each call is logged and a panic
// in a handler becomes an Internal error instead of crashing the process.
package grpcserver

import (
	"fmt"
	"time"

	"google.golang.org/grpc"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// New returns a gRPC server that logs every unary call and recovers from panics in handlers.
func New(log logger.Logger) *grpc.Server {
	return grpc.NewServer(grpc.ChainUnaryInterceptor(
		logUnary(log),
		recoverUnary(log),
	))
}

// GracefulStop waits up to d for in-flight calls to finish, then stops srv by force.
func GracefulStop(srv *grpc.Server, d time.Duration) error {
	done := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-time.After(d):
		srv.Stop()
		<-done
		return fmt.Errorf("gRPC server stop time out after %s", d)
	}
}
