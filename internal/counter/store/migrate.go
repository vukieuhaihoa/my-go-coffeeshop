package store

import (
	"context"
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
)

// migrations holds the SQL files that build the counter schema, one version after another.
// They are built into the binary: the counter needs no file next to it to set up its tables.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Migrate brings the counter schema in the database at url up to the newest migration.
// It records the version it reached in the table counter_schema_migrations, so a second call changes nothing.
// Several counters may call it at once: PostgreSQL lets one of them migrate while the others wait.
func Migrate(ctx context.Context, url string, log logger.Logger) error {
	src, err := iofs.New(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	db, err := postgres.Open(ctx, url, postgres.WithRetry(1, 0))
	if err != nil {
		return err
	}
	// The table has the name of the service: day 12 adds the schemas of other services to the same database.
	driver, err := pgx.WithInstance(db, &pgx.Config{MigrationsTable: "counter_schema_migrations"})
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("open migration driver: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		_ = driver.Close()
		return fmt.Errorf("prepare migrations: %w", err)
	}
	// Close also closes db.
	defer func() { _, _ = m.Close() }()

	from, err := version(m)
	if err != nil {
		return err
	}
	if err = m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("migrate up: %w", err)
	}
	to, err := version(m)
	if err != nil {
		return err
	}

	log.Info("database schema is ready", "from_version", from, "version", to)
	return nil
}

// version returns the version the database is at, 0 if no migration has run yet.
func version(m *migrate.Migrate) (uint, error) {
	v, _, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return v, nil
}
