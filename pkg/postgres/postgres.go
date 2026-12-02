// Package postgres opens a pool of connections to PostgreSQL through database/sql.
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver with database/sql

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// pingTimeout bounds one attempt to reach the database.
const pingTimeout = 2 * time.Second

type options struct {
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
	attempts        int
	retryDelay      time.Duration
	log             logger.Logger
}

// Option changes how Open sets up the pool.
type Option func(*options)

// WithMaxOpenConns limits how many connections the pool opens at the same time.
func WithMaxOpenConns(n int) Option {
	return func(o *options) { o.maxOpenConns = n }
}

// WithMaxIdleConns limits how many unused connections the pool keeps open.
func WithMaxIdleConns(n int) Option {
	return func(o *options) { o.maxIdleConns = n }
}

// WithConnMaxLifetime closes a connection once it is older than d.
func WithConnMaxLifetime(d time.Duration) Option {
	return func(o *options) { o.connMaxLifetime = d }
}

// WithRetry makes Open try to reach the database up to attempts times, waiting delay between tries.
func WithRetry(attempts int, delay time.Duration) Option {
	return func(o *options) {
		o.attempts = attempts
		o.retryDelay = delay
	}
}

// WithLogger makes Open log every failed attempt.
func WithLogger(log logger.Logger) Option {
	return func(o *options) { o.log = log }
}

// Open returns a pool of connections to the database at url, after checking that the database answers.
// It stops waiting as soon as ctx is done.
func Open(ctx context.Context, url string, opts ...Option) (*sql.DB, error) {
	o := options{
		maxOpenConns:    10,
		maxIdleConns:    10,
		connMaxLifetime: 30 * time.Minute,
		attempts:        10,
		retryDelay:      time.Second,
	}
	for _, opt := range opts {
		opt(&o)
	}

	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	db.SetMaxOpenConns(o.maxOpenConns)
	db.SetMaxIdleConns(o.maxIdleConns)
	db.SetConnMaxLifetime(o.connMaxLifetime)

	for attempt := 1; ; attempt++ {
		err = ping(ctx, db)
		if err == nil {
			return db, nil
		}

		if attempt >= o.attempts || ctx.Err() != nil {
			break
		}

		if o.log != nil {
			o.log.Warn("postgres is not ready", "attempt", attempt, "error", err)
		}

		select {
		case <-ctx.Done():
		case <-time.After(o.retryDelay):
		}
	}

	_ = db.Close()
	return nil, fmt.Errorf("ping database: %w", err)
}

func ping(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	return db.PingContext(ctx)
}
