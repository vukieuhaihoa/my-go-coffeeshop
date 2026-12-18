package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// Migrate brings the schema of one service in the database at url up to its newest migration.
// files must hold the SQL files in a directory named migrations: embed them with //go:embed migrations/*.sql.
// The version reached is recorded in the table <service>_schema_migrations: one table per service,
// because the services keep their schemas in the same database. A second call changes nothing.
// Several instances may call it at once: PostgreSQL lets one of them migrate while the others wait.
func Migrate(ctx context.Context, url, service string, files fs.FS, log logger.Logger) error {
	src, err := iofs.New(files, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations of %s: %w", service, err)
	}

	db, err := Open(ctx, url, WithRetry(1, 0))
	if err != nil {
		return err
	}
	driver, err := pgx.WithInstance(db, &pgx.Config{MigrationsTable: service + "_schema_migrations"})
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
		return fmt.Errorf("migrate %s up: %w", service, err)
	}
	to, err := version(m)
	if err != nil {
		return err
	}

	log.Info("database schema is ready", "service", service, "from_version", from, "version", to)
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
