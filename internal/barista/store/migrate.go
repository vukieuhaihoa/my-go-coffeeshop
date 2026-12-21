package store

import (
	"context"
	"embed"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
)

// migrations holds the SQL files that build the barista schema, one version after another.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Migrate brings the barista schema in the database at url up to the newest migration.
// It records the version it reached in the table barista_schema_migrations (see postgres.Migrate).
func Migrate(ctx context.Context, url string, log logger.Logger) error {
	return postgres.Migrate(ctx, url, "barista", migrations, log)
}
