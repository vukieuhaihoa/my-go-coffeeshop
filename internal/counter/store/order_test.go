package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"golang.org/x/sync/errgroup"

	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/counter/domain"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/postgres"
)

// newOrders returns the repository under test. The events of the orders it saves go to an exchange of
// the test, and their outbox rows are deleted after the test (see testExchange).
func newOrders(t *testing.T, db *sql.DB) *Orders {
	t.Helper()
	return NewOrders(db, testExchange(t, db))
}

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
	orders := newOrders(t, db)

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
	orders := newOrders(t, db)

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

	err := newOrders(t, db).Save(ctx, bad)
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

func TestSaveWritesOneOutboxMessagePerEvent(t *testing.T) {
	db := openDB(t)
	exchange := testExchange(t, db)
	ctx := context.Background()
	o := newOrder(t, "")
	deleteOrder(t, db, o.ID)

	if err := NewOrders(db, exchange).Save(ctx, o); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rows, err := db.QueryContext(ctx,
		"SELECT routing_key, body, sent_at IS NULL FROM counter.outbox WHERE exchange = $1 ORDER BY id", exchange)
	if err != nil {
		t.Fatalf("query outbox: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var (
		keys      []string
		lineItems []uuid.UUID
	)
	for rows.Next() {
		var (
			key    string
			body   []byte
			unsent bool
		)
		if err := rows.Scan(&key, &body, &unsent); err != nil {
			t.Fatalf("scan outbox row: %v", err)
		}
		if !unsent {
			t.Errorf("message %s is marked sent already, want not sent yet", key)
		}
		// BaristaOrdered and KitchenOrdered give the same JSON: read both as a BaristaOrdered.
		var e event.BaristaOrdered
		if err := json.Unmarshal(body, &e); err != nil {
			t.Fatalf("decode body %s: %v", body, err)
		}
		if e.OrderID != o.ID {
			t.Errorf("message %s: order ID %s, want %s", key, e.OrderID, o.ID)
		}
		keys = append(keys, key)
		lineItems = append(lineItems, e.LineItemID)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read outbox: %v", err)
	}

	wantKeys := []string{event.BaristaOrderKey, event.BaristaOrderKey, event.KitchenOrderKey}
	if !slices.Equal(keys, wantKeys) {
		t.Errorf("routing keys %v, want %v", keys, wantKeys)
	}
	wantItems := lo.Map(o.LineItems(), func(item domain.LineItem, _ int) uuid.UUID { return item.ID })
	if !slices.Equal(lineItems, wantItems) {
		t.Errorf("line items %v, want %v", lineItems, wantItems)
	}
}

func TestSaveWritesNoOrderIfItsEventsCannotBeSaved(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	o := newOrder(t, "")
	deleteOrder(t, db, o.ID)

	// An empty exchange breaks the CHECK of the outbox, after the order and its items are written.
	err := NewOrders(db, "").Save(ctx, o)
	if err == nil {
		t.Fatal("Save with an empty exchange: expected an error, got nil")
	}
	t.Logf("Save: %v", err)

	var orders, items int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM counter.orders WHERE id = $1", o.ID).Scan(&orders); err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM counter.line_items WHERE order_id = $1", o.ID).Scan(&items); err != nil {
		t.Fatalf("count line items: %v", err)
	}
	if orders != 0 || items != 0 {
		t.Errorf("after a failed Save: %d order rows and %d line item rows, want 0 and 0", orders, items)
	}
}

func TestByIDUnknownOrder(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	_, err := newOrders(t, db).ByID(ctx, uuid.Must(uuid.NewV7()))
	if err == nil {
		t.Fatal("ByID of unknown order: expected an error, got nil")
	}
	if !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("ByID of unknown order: expected error wrapping ErrOrderNotFound, got %v", err)
	}
}

// statuses returns the status of each item of o, in order.
func statuses(o *domain.Order) []domain.ItemStatus {
	return lo.Map(o.LineItems(), func(item domain.LineItem, _ int) domain.ItemStatus {
		return item.Status
	})
}

// markReady returns a change for Update: it marks the items with the given IDs ready.
func markReady(ids ...uuid.UUID) func(*domain.Order) error {
	return func(o *domain.Order) error {
		for _, id := range ids {
			if err := o.MarkItemReady(id); err != nil {
				return err
			}
		}
		return nil
	}
}

// checkStatuses fails the test if the order with the given ID, read back from the database,
// does not have the item statuses and the order status given.
func checkStatuses(t *testing.T, orders *Orders, id uuid.UUID, wantItems []domain.ItemStatus, wantOrderStatus domain.OrderStatus) {
	t.Helper()
	got, err := orders.ByID(context.Background(), id)
	if err != nil {
		t.Fatalf("ByID: %v", err)
	}

	if !slices.Equal(statuses(got), wantItems) {
		t.Errorf("ByID: expected item statuses %v, got %v", wantItems, statuses(got))
	}
	if got.Status() != wantOrderStatus {
		t.Errorf("ByID: expected order status %s, got %s", wantOrderStatus, got.Status())
	}
}

func TestUpdateSavesTheChanges(t *testing.T) {
	db := openDB(t)
	orders := newOrders(t, db)
	ctx := context.Background()

	o := newOrder(t, "") // LATTE, CAPPUCCINO, CROISSANT
	deleteOrder(t, db, o.ID)
	if err := orders.Save(ctx, o); err != nil {
		t.Fatalf("Save: %v", err)
	}

	items := o.LineItems()
	pending, ready := domain.ItemPending, domain.ItemReady

	if err := orders.Update(ctx, o.ID, markReady(items[0].ID)); err != nil {
		t.Fatalf("Update: %v", err)
	}
	checkStatuses(t, orders, o.ID, []domain.ItemStatus{ready, pending, pending}, domain.OrderPlaced)

	if err := orders.Update(ctx, o.ID, markReady(items[1].ID, items[2].ID)); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if err := orders.Update(ctx, o.ID, markReady(items[1].ID, items[2].ID)); err != nil {
		t.Fatalf("Update: %v", err)
	}
	checkStatuses(t, orders, o.ID, []domain.ItemStatus{ready, ready, ready}, domain.OrderFulfilled)
}

func TestUpdateSavesNothingWhenChangeFails(t *testing.T) {
	db := openDB(t)
	orders := newOrders(t, db)
	ctx := context.Background()

	o := newOrder(t, "") // LATTE, CAPPUCCINO, CROISSANT
	deleteOrder(t, db, o.ID)
	if err := orders.Save(ctx, o); err != nil {
		t.Fatalf("Save: %v", err)
	}

	errStop := errors.New("stop")
	err := orders.Update(ctx, o.ID, func(o *domain.Order) error {
		// The item is marked in memory, but change fails: nothing may be saved.
		_ = o.MarkItemReady(o.LineItems()[0].ID)
		return errStop
	})
	if !errors.Is(err, errStop) {
		t.Fatalf("Update: expected error %v, got %v", errStop, err)
	}
	checkStatuses(t, orders, o.ID, []domain.ItemStatus{domain.ItemPending, domain.ItemPending, domain.ItemPending}, domain.OrderPlaced)
}

func TestUpdateUnknownOrder(t *testing.T) {
	db := openDB(t)
	orders := newOrders(t, db)
	ctx := context.Background()
	id := uuid.Must(uuid.NewV7())
	var called bool
	err := orders.Update(ctx, id, func(_ *domain.Order) error {
		called = true
		return nil
	})
	if err == nil {
		t.Fatal("Update of unknown order: expected an error, got nil")
	}
	if !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("Update of unknown order: expected error wrapping ErrOrderNotFound, got %v", err)
	}
	if called {
		t.Fatal("Update of unknown order: change was called, want not called")
	}
}

// Two stations finish the two drinks of one order at the same moment. Each Update reads the order,
// waits a little (as if the work took time), then marks its drink. Without the lock, both read
// "nothing is ready", and the one that writes last puts the other drink back to pending.
func TestUpdateWaitsForAnotherUpdateOfTheSameOrder(t *testing.T) {
	db := openDB(t)
	orders := newOrders(t, db)
	ctx := context.Background()

	o := domain.NewOrder("ORDER_SOURCE_WEB", "LOCATION_ATLANTA", "")
	for _, name := range []string{"LATTE", "ESPRESSO"} {
		if err := o.AddLineItem(name, 4.5, domain.Barista); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}

	deleteOrder(t, db, o.ID)
	if err := orders.Save(ctx, o); err != nil {
		t.Fatalf("Save: %v", err)
	}

	var g errgroup.Group
	for _, item := range o.LineItems() {
		g.Go(func() error {
			return orders.Update(ctx, o.ID, func(o *domain.Order) error {
				time.Sleep(50 * time.Millisecond) // the other Update starts meanwhile
				return o.MarkItemReady(item.ID)
			})
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatalf("Update: %v", err)
	}

	ready := domain.ItemReady
	checkStatuses(t, orders, o.ID, []domain.ItemStatus{ready, ready}, domain.OrderFulfilled)
}

func TestRecentGivesWholeOrdersNewestFirst(t *testing.T) {
	db := openDB(t)
	orders := newOrders(t, db)
	ctx := context.Background()

	// Three orders of three items each, saved one after the other.
	var saved []*domain.Order
	for range 3 {
		o := newOrder(t, "")
		deleteOrder(t, db, o.ID)
		if err := orders.Save(ctx, o); err != nil {
			t.Fatalf("Save: %v", err)
		}
		saved = append(saved, o)
	}

	// The limit counts orders, not rows: two orders are six rows here.
	got, err := orders.Recent(ctx, 2)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Recent(2): %d orders, want 2", len(got))
	}
	if got[0].PlacedAt.Before(got[1].PlacedAt) {
		t.Errorf("Recent(2): placed at %v then %v, want the newest first", got[0].PlacedAt, got[1].PlacedAt)
	}
	// Each order comes whole: the same items as ByID reads.
	for _, o := range got {
		want, byIDErr := orders.ByID(ctx, o.ID)
		if byIDErr != nil {
			t.Fatalf("ByID: %v", byIDErr)
		}
		if !slices.Equal(o.LineItems(), want.LineItems()) || o.Status() != want.Status() {
			t.Errorf("Recent: order %s has items %v, status %s; ByID reads %v, %s",
				o.ID, o.LineItems(), o.Status(), want.LineItems(), want.Status())
		}
	}

	// Tests of other packages may save orders at the same time, so the two newest orders
	// are not always ours. Asking for more, ours must all be there, the last saved first.
	all, err := orders.Recent(ctx, 100)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	ids := lo.Map(all, func(o *domain.Order, _ int) uuid.UUID { return o.ID })
	newest, middle, oldest := slices.Index(ids, saved[2].ID), slices.Index(ids, saved[1].ID), slices.Index(ids, saved[0].ID)
	if newest < 0 || middle < 0 || oldest < 0 || newest > middle || middle > oldest {
		t.Errorf("Recent(100): our orders at positions %d, %d, %d (-1: missing), want them in that order",
			newest, middle, oldest)
	}
}
