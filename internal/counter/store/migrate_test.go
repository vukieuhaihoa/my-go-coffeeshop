package store

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

func discardLogger(t *testing.T) logger.Logger {
	t.Helper()
	lg, err := logger.NewSlogLogger(io.Discard, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	return lg
}

func TestMigrateTwiceChangesNothing(t *testing.T) {
	db := openDB(t) // migrates once

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	if err = Migrate(context.Background(), testURL(t), lg); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	t.Log(strings.TrimSpace(buf.String()))

	var (
		version int
		dirty   bool
	)
	err = db.QueryRowContext(context.Background(),
		"SELECT version, dirty FROM counter_schema_migrations").Scan(&version, &dirty)
	if err != nil {
		t.Fatalf("query schema migrations: %v", err)
	}

	if dirty {
		t.Errorf("dirty: got %v, want false", dirty)
	}

	logs := buf.String()
	if !strings.Contains(logs, fmt.Sprintf("from_version=%d version=%d", version, version)) {
		t.Errorf("log does not contain from_version=%d version=%d:\n%s", version, version, logs)
	}
}
