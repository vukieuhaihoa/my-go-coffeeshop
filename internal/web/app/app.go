// Package app runs the web service: it serves the shop page and tells the page where the proxy is.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/web/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

const shutdownTimeout = 5 * time.Second

// App serves the files of the shop page over HTTP.
type App struct {
	cfg   *config.Config
	log   logger.Logger
	files fs.FS
}

// New creates the web service. files holds index.html at its root.
func New(cfg *config.Config, log logger.Logger, files fs.FS) *App {
	return &App{cfg: cfg, log: log, files: files}
}

// Run serves HTTP on lis until ctx is done, then shuts the server down.
func (a *App) Run(ctx context.Context, lis net.Listener) error {
	srv := &http.Server{
		Handler:           a.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		a.log.Info("starting HTTP server", "address", lis.Addr().String(), "proxy_url", a.cfg.ProxyURL)
		if err := srv.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server: %w", err)
		}
		return nil
	})

	g.Go(func() error {
		<-gctx.Done()
		a.log.Info("shutting down", "reason", context.Cause(gctx))
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			return fmt.Errorf("HTTP server shutdown: %w", err)
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		return fmt.Errorf("run error: %w", err)
	}

	a.log.Info("bye")
	return nil
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(a.files))
	mux.HandleFunc("GET /api/config", a.pageConfig)
	return mux
}

// pageConfig is what the page asks for before its first API call.
type pageConfig struct {
	ProxyURL string `json:"proxyUrl"`
}

func (a *App) pageConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(pageConfig{ProxyURL: a.cfg.ProxyURL}); err != nil {
		a.log.Error("failed to write page config", "error", err)
	}
}
