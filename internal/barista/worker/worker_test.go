package worker

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

func TestBarista_Handle(t *testing.T) {
	tests := []struct {
		name    string
		body    []byte
		wantErr bool
	}{
		{
			name:    "one drink",
			body:    []byte(`{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b","item_type":"LATTE"}`),
			wantErr: false,
		},
		{
			name:    "no order ID",
			body:    []byte(`{"item_type":"LATTE"`),
			wantErr: true,
		},
		{
			name:    "no item type",
			body:    []byte(`{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b"}`),
			wantErr: true,
		},
		{
			name:    "bad order id",
			body:    []byte(`{"order_id":"42","item_type":"LATTE"}`),
			wantErr: true,
		},
		{
			name:    "wrong json",
			body:    []byte(`{"items":["LATTE"]}`),
			wantErr: true,
		},
		{
			name:    "invalid json",
			body:    []byte(`latte please`),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			lg, err := logger.NewSlogLogger(&buf, "debug")
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}
			b := New(lg, 0)
			err = b.Handle(context.Background(), tt.body)
			if (err != nil) != tt.wantErr {
				t.Errorf("Handle() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandleStopsBrewingWhenContextIsDone(t *testing.T) {
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = New(lg, time.Hour).Handle(ctx, []byte(`{"order_id":"0196b4a4-2f8e-7a43-9b1e-3c5d7e9f1a2b","item_type":"LATTE"}`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Handle() error = %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d >= 1*time.Second {
		t.Errorf("Handle() took %v, want < 1s", d)
	}
	logs := buf.String()
	if strings.Contains(logs, "drink ready") {
		t.Errorf("Handle() logs = %q, want no logs or just \"drink ready\"", logs)
	}
}
