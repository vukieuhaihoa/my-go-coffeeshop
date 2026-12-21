package store

import (
	"context"
	"database/sql"
	"io"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
)

// openDB connects to the test database and migrates the barista schema, or skips the test if there is none.
func openDB(t *testing.T) *sql.DB {
	t.Helper()
	url := os.Getenv("POSTGRES_TEST_URL")
	if url == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}

	lg, err := logger.NewSlogLogger(io.Discard, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	if err = Migrate(context.Background(), url, lg); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	db, err := postgres.Open(context.Background(), url, postgres.WithRetry(1, 0))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSaveKeepsOneRowPerLineItem(t *testing.T) {
	db := openDB(t)
	drinks := NewDrinks(db)
	ctx := context.Background()

	first := event.ItemReady{
		OrderID:    uuid.New(),
		LineItemID: uuid.New(),
		ItemType:   "LATTE",
		ReadyAt:    time.Now().UTC().Truncate(time.Microsecond), // PostgreSQL keeps microseconds
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM barista.drinks WHERE line_item_id = $1", first.LineItemID)
	})

	// The same line item twice, as when RabbitMQ delivers a message again: the second Save changes nothing.
	again := first
	again.ReadyAt = first.ReadyAt.Add(time.Minute)
	for _, d := range []event.ItemReady{first, again} {
		if err := drinks.Save(ctx, d); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}

	var (
		rows   int
		madeAt time.Time
	)
	err := db.QueryRowContext(ctx,
		"SELECT count(*), min(made_at) FROM barista.drinks WHERE line_item_id = $1", first.LineItemID,
	).Scan(&rows, &madeAt)
	if err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 1 {
		t.Errorf("rows for the line item: got %d, want 1", rows)
	}
	if !madeAt.Equal(first.ReadyAt) {
		t.Errorf("made_at: got %v, want %v (the first Save)", madeAt, first.ReadyAt)
	}
}
