package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/event"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

const croissant = `{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b","line_item_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2c","item_type":"CROISSANT"}`

// fakePublisher fails the first failures calls, then keeps what it is given.
type fakePublisher struct {
	failures int
	calls    int
	keys     []string
	bodies   [][]byte
}

func (p *fakePublisher) Publish(_ context.Context, routingKey string, body []byte) error {
	p.calls++
	if p.calls <= p.failures {
		return errors.New("rabbitmq: not connected")
	}
	p.keys = append(p.keys, routingKey)
	p.bodies = append(p.bodies, body)
	return nil
}

// fakeFoods fails the first failures calls, then keeps what it is given.
type fakeFoods struct {
	failures int
	calls    int
	saved    []event.ItemReady
}

func (d *fakeFoods) Save(_ context.Context, food event.ItemReady) error {
	d.calls++
	if d.calls <= d.failures {
		return errors.New("postgres: connection refused")
	}
	d.saved = append(d.saved, food)
	return nil
}

func newKitchen(t *testing.T, buf *bytes.Buffer, cookTime time.Duration, pub Publisher, d Foods) *Kitchen {
	t.Helper()
	lg, err := logger.NewSlogLogger(buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	b := New(lg, cookTime, pub, d)
	b.retryDelay = time.Millisecond
	return b
}

func TestKitchen_Handle(t *testing.T) {
	tests := []struct {
		name    string
		body    []byte
		wantErr bool
	}{
		{
			name:    "one food",
			body:    []byte(croissant),
			wantErr: false,
		},
		{
			name:    "no line item ID",
			body:    []byte(`{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b","item_type":"CROISSANT"}`),
			wantErr: true,
		},
		{
			name:    "no item type",
			body:    []byte(`{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b"}`),
			wantErr: true,
		},
		{
			name:    "bad order id",
			body:    []byte(`{"order_id":"42","item_type":"CROISSANT"}`),
			wantErr: true,
		},
		{
			name:    "invalid json",
			body:    []byte(`croissant please`),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			b := newKitchen(t, &buf, 0, &fakePublisher{}, &fakeFoods{})
			err := b.Handle(context.Background(), tt.body)
			if (err != nil) != tt.wantErr {
				t.Errorf("Handle() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandleStopsCookingWhenContextIsDone(t *testing.T) {
	var buf bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	pub := &fakePublisher{}
	foods := &fakeFoods{}

	b := newKitchen(t, &buf, time.Hour, pub, foods)

	start := time.Now()
	err := b.Handle(ctx, []byte(croissant))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Handle() error = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d >= 1*time.Second {
		t.Errorf("Handle() took %v, want < 1s", d)
	}
	if pub.calls != 0 {
		t.Errorf("expected no calls to publisher, got %d", pub.calls)
	}
	logs := buf.String()
	if strings.Contains(logs, "food ready") {
		t.Errorf("Handle() logs = %q, want no logs or just \"food ready\"", logs)
	}
}

func TestHandleTellsTheCounterTheFoodIsReady(t *testing.T) {
	var buf bytes.Buffer
	pub := &fakePublisher{}
	foods := &fakeFoods{}
	b := newKitchen(t, &buf, 0, pub, foods)

	err := b.Handle(context.Background(), []byte(croissant))
	if err != nil {
		t.Fatalf("Handle() error = %v, want nil", err)
	}

	if len(foods.saved) != 1 || foods.saved[0].LineItemID.String() != "0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2c" {
		t.Errorf("saved foods = %+v, want the food of line item 0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2c", foods.saved)
	}

	if pub.calls != 1 {
		t.Errorf("expected 1 call to publisher, got %d", pub.calls)
	}

	if pub.keys[0] != event.FoodReadyKey {
		t.Errorf("expected key %s, got %s", event.FoodReadyKey, pub.keys[0])
	}

	var ready event.FoodReady
	if err := json.Unmarshal(pub.bodies[0], &ready); err != nil {
		t.Fatalf("unmarshal food ready event: %v", err)
	}

	if ready.LineItemID.String() != "0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2c" {
		t.Errorf("expected line item ID 0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2c, got %s", ready.LineItemID)
	}

	if ready.ItemType != "CROISSANT" {
		t.Errorf("expected item type CROISSANT, got %s", ready.ItemType)
	}
}

func TestHandleTriesAgainUntilTheCounterIsTold(t *testing.T) {
	var buf bytes.Buffer
	pub := &fakePublisher{failures: 2}
	d := &fakeFoods{}
	if err := newKitchen(t, &buf, 0, pub, d).Handle(context.Background(), []byte(croissant)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	t.Log("\n" + buf.String())
	if pub.calls != 3 {
		t.Errorf("expected 3 calls to publisher, got %d", pub.calls)
	}
	if count := strings.Count(buf.String(), "cannot tell the counter yet"); count != 2 {
		t.Errorf("expected 2 log entries about cannot tell the counter yet, got %d", count)
	}
}

func TestHandleStopsSendingWhenContextIsDone(t *testing.T) {
	var buf bytes.Buffer
	pub := &fakePublisher{failures: 1_000_000} // the counter can never be told

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := newKitchen(t, &buf, 0, pub, &fakeFoods{}).Handle(ctx, []byte(croissant))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Handle() error = %v, want context.DeadlineExceeded", err)
	}
	t.Logf("Handle: %v (after %d tries)", err, pub.calls)
}

func TestHandleTriesAgainUntilTheFoodIsRecorded(t *testing.T) {
	var buf bytes.Buffer
	foods := &fakeFoods{failures: 2}
	pub := &fakePublisher{}
	if err := newKitchen(t, &buf, 0, pub, foods).Handle(context.Background(), []byte(croissant)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if foods.calls != 3 || len(foods.saved) != 1 {
		t.Errorf("Save: %d calls, %d saved; want 3 calls, 1 saved", foods.calls, len(foods.saved))
	}
	if count := strings.Count(buf.String(), "cannot record the food yet"); count != 2 {
		t.Errorf("log has %d \"cannot record the food yet\", want 2", count)
	}
	if pub.calls != 1 {
		t.Errorf("Publish: %d calls, want 1", pub.calls)
	}
}

func TestHandleTellsTheCounterOnlyAfterRecording(t *testing.T) {
	var buf bytes.Buffer
	foods := &fakeFoods{failures: 1_000_000} // the database never answers
	pub := &fakePublisher{}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := newKitchen(t, &buf, 0, pub, foods).Handle(ctx, []byte(croissant))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Handle() error = %v, want context.DeadlineExceeded", err)
	}
	if pub.calls != 0 {
		t.Errorf("Publish: %d calls, want 0: the counter hears of a food only once it is recorded", pub.calls)
	}
}
