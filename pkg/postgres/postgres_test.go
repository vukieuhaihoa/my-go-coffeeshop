package postgres

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// nobody listens on port 1, so every attempt fails at once with "connection refused".
const deadURL = "postgres://postgres@127.0.0.1:1/postgres?sslmode=disable"

func TestOpenGivesUpAfterAttempts(t *testing.T) {
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	start := time.Now()
	db, err := Open(context.Background(), deadURL, WithRetry(3, 10*time.Millisecond), WithLogger(lg))
	if err == nil {
		_ = db.Close()
		t.Fatal("expected an error, got nil")
	}
	// TODO: time.Since(start) dưới 1 giây

	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("expected error to contain 'connection refused', got %q", err.Error())
	}

	if count := strings.Count(buf.String(), "postgres is not ready"); count != 2 {
		t.Errorf("expected 2 log messages, got %d", count)
	}

	if time.Since(start) >= time.Second {
		t.Errorf("expected Open to give up quickly, took %v", time.Since(start))
	}
}

func TestOpenStopsWhenContextIsDone(t *testing.T) {
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	db, err := Open(ctx, deadURL, WithRetry(10, 100*time.Millisecond), WithLogger(lg))
	if err == nil {
		_ = db.Close()
		t.Fatal("expected an error, got nil")
	}

	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Errorf("expected error to contain 'context deadline exceeded', got %q", err.Error())
	}

	if time.Since(start) >= time.Second {
		t.Errorf("expected Open to give up quickly, took %v", time.Since(start))
	}
}

func TestOpenConnects(t *testing.T) {
	url := os.Getenv("POSTGRES_TEST_URL")
	if url == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	db, err := Open(context.Background(), url, WithLogger(lg))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			t.Logf("close database: %v", cerr)
		}
	}()

	var version string
	if err := db.QueryRowContext(context.Background(), "SHOW server_version").Scan(&version); err != nil {
		t.Fatalf("query server version: %v", err)
	}
	t.Logf("connected to PostgreSQL %s", version)
}
