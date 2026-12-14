package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
)

// testURL returns POSTGRES_TEST_URL, or skips the test when it is not set.
func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("POSTGRES_TEST_URL")
	if url == "" {
		t.Skip("POSTGRES_TEST_URL not set, skipping test")
	}
	return url
}

// openDB connects to the test database and migrates it, or skips the test if there is none.
func openDB(t *testing.T) *sql.DB {
	t.Helper()
	url := testURL(t)

	if err := Migrate(context.Background(), url, discardLogger(t)); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	db, err := postgres.Open(context.Background(), url, postgres.WithRetry(1, 0))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// deleteOrder removes an order after the test. Its line items go with it (ON DELETE CASCADE).
func deleteOrder(t *testing.T, db *sql.DB, id uuid.UUID) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), "DELETE FROM counter.orders WHERE id = $1", id); err != nil {
			t.Errorf("delete order %s: %v", id, err)
		}
	})
}

// newOrder creates a new order for testing, with no line items. It fails the test if it cannot be created.
func newOrder(t *testing.T, loyaltyMemberID string) *domain.Order {
	t.Helper()
	o := domain.NewOrder("ORDER_SOURCE_WEB", "LOCATION_ATLANTA", loyaltyMemberID)
	err := o.AddLineItem("LATTE", 4.5, domain.Barista)
	if err != nil {
		t.Fatalf("add line item to order: %v", err)
	}
	err = o.AddLineItem("CAPPUCCINO", 4.5, domain.Barista)
	if err != nil {
		t.Fatalf("add line item to order: %v", err)
	}
	err = o.AddLineItem("CROISSANT", 3.25, domain.Kitchen)
	if err != nil {
		t.Fatalf("add line item to order: %v", err)
	}
	return o
}

func TestSaveThenByIDGivesBackTheSameOrder(t *testing.T) {
	db := openDB(t)
	orders := NewOrders(db)

	for _, loyalty := range []string{"", "member-42"} {
		t.Run("loyalty="+loyalty, func(t *testing.T) {
			ctx := context.Background()
			want := newOrder(t, loyalty)
			deleteOrder(t, db, want.ID)

			if err := orders.Save(ctx, want); err != nil {
				t.Fatalf("Save: %v", err)
			}
			got, err := orders.ByID(ctx, want.ID)
			if err != nil {
				t.Fatalf("ByID: %v", err)
			}

			if got.ID != want.ID {
				t.Errorf("ByID: expected ID %s, got %s", want.ID, got.ID)
			}
			if got.OrderSource != want.OrderSource {
				t.Errorf("ByID: expected source %s, got %s", want.OrderSource, got.OrderSource)
			}
			if got.Location != want.Location {
				t.Errorf("ByID: expected location %s, got %s", want.Location, got.Location)
			}
			if got.LoyaltyMemberID != want.LoyaltyMemberID {
				t.Errorf("ByID: expected loyalty member ID %s, got %s", want.LoyaltyMemberID, got.LoyaltyMemberID)
			}
			if !got.PlacedAt.Equal(want.PlacedAt) {
				t.Errorf("ByID: expected placed at %v, got %v", want.PlacedAt, got.PlacedAt)
			}
			if got.Status() != domain.OrderPlaced {
				t.Errorf("ByID: expected status %s, got %s", domain.OrderPlaced, got.Status())
			}
			if !slices.Equal(got.LineItems(), want.LineItems()) {
				t.Errorf("ByID: expected line items %v, got %v", want.LineItems(), got.LineItems())
			}
			if got.Total() != 12.25 {
				t.Errorf("ByID: expected total 12.25, got %v", got.Total())
			}
		})
	}
}

func TestSaveStoresNoLoyaltyMemberAsNull(t *testing.T) {
	db := openDB(t)
	orders := NewOrders(db)

	ctx := context.Background()
	want := newOrder(t, "")
	deleteOrder(t, db, want.ID)

	if err := orders.Save(ctx, want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	var loyalty sql.NullString
	err := db.QueryRowContext(ctx, "SELECT loyalty_member_id FROM counter.orders WHERE id = $1", want.ID).Scan(&loyalty)
	if err != nil {
		t.Fatalf("query order: %v", err)
	}
	if loyalty.Valid {
		t.Errorf("expected loyalty member ID to be NULL, got %q", loyalty.String)
	}
}

func TestSaveIsAllOrNothing(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()

	// The second item breaks the CHECK on station, after the order row is already written.
	bad := domain.RestoreOrder(uuid.Must(uuid.NewV7()), "ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "",
		domain.OrderPlaced,
		time.Now(), []domain.LineItem{
			{ID: uuid.Must(uuid.NewV7()), ItemType: "LATTE", Price: 4.5, Station: domain.Barista, Status: domain.ItemPending},
			{ID: uuid.Must(uuid.NewV7()), ItemType: "LATTE", Price: 4.5, Station: "bar", Status: domain.ItemPending}, // invalid station
		})
	deleteOrder(t, db, bad.ID)

	err := NewOrders(db).Save(ctx, bad)
	if err == nil {
		t.Fatal("Save of a line item with a wrong station: expected an error, got nil")
	}
	t.Logf("Save: %v", err)

	var orders, items int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM counter.orders WHERE id = $1", bad.ID).Scan(&orders); err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM counter.line_items WHERE order_id = $1", bad.ID).Scan(&items); err != nil {
		t.Fatalf("count line items: %v", err)
	}
	if orders != 0 || items != 0 {
		t.Errorf("after a failed Save: %d order rows and %d line item rows, want 0 and 0", orders, items)
	}
}

func TestByIDUnknownOrder(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	_, err := NewOrders(db).ByID(ctx, uuid.Must(uuid.NewV7()))
	if err == nil {
		t.Fatal("ByID of unknown order: expected an error, got nil")
	}
	if !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("ByID of unknown order: expected error wrapping ErrOrderNotFound, got %v", err)
	}
}

func TestMarkItemReady(t *testing.T) {
	db := openDB(t)
	orders := NewOrders(db)
	ctx := context.Background()

	o := newOrder(t, "")
	deleteOrder(t, db, o.ID)
	if err := orders.Save(ctx, o); err != nil {
		t.Fatalf("Save: %v", err)
	}
	latte := o.LineItems()[0]

	// Twice: the same event may arrive twice, and the second time must not fail.
	// TODO: gọi orders.MarkItemReady(ctx, latte.ID) hai lần (for range 2), lỗi thì t.Fatalf
	for i := 0; i < 2; i++ {
		if err := orders.MarkItemReady(ctx, latte.ID); err != nil {
			t.Fatalf("MarkItemReady: %v", err)
		}
	}
	// TODO: đọc lại bằng orders.ByID. LATTE phải là domain.ItemReady,
	//       hai món còn lại (CAPPUCCINO, CROISSANT) vẫn là domain.ItemPending
	o, err := orders.ByID(ctx, o.ID)
	if err != nil {
		t.Fatalf("ByID: %v", err)
	}
	if o.LineItems()[0].Status != domain.ItemReady {
		t.Errorf("expected LATTE to be ready, got %v", o.LineItems()[0].Status)
	}
	if o.LineItems()[1].Status != domain.ItemPending {
		t.Errorf("expected CAPPUCINO to be pending, got %v", o.LineItems()[1].Status)
	}
	if o.LineItems()[2].Status != domain.ItemPending {
		t.Errorf("expected CROISSANT to be pending, got %v", o.LineItems()[2].Status)
	}
	// TODO: MarkItemReady(ctx, uuid.New()) phải trả lỗi mà errors.Is(err, ErrLineItemNotFound)
	if err := orders.MarkItemReady(ctx, uuid.Must(uuid.NewV7())); err == nil {
		t.Fatal("MarkItemReady of unknown line item: expected an error, got nil")
	} else if !errors.Is(err, ErrLineItemNotFound) {
		t.Fatalf("MarkItemReady of unknown line item: expected error wrapping ErrLineItemNotFound, got %v", err)
	}
}
