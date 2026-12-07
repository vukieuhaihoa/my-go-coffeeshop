package rabbitmq

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

// nobody listens on port 1, so every attempt fails at once with "connection refused".
const deadURL = "amqp://127.0.0.1:1/"

func TestDialWaitsLongerAfterEachFailure(t *testing.T) {
	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "debug")
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}

	start := time.Now()
	_, err = Dial(context.Background(), deadURL, WithAttempts(4), WithBackoff(10*time.Millisecond, 25*time.Millisecond), WithLogger(lg))
	if err == nil {
		t.Fatal("Dial to a dead address: expected an error, got nil")
	}

	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("Dial to a dead address: expected error containing %q, got %v", "connection refused", err)
	}

	logs := buf.String()
	if count := strings.Count(logs, "rabbitmq is not ready"); count != 3 {
		t.Errorf("expected 3 log entries about rabbitmq not ready, got %d:\n%s", count, logs)
	}

	// 10ms, then twice as long, then capped at 25ms.
	for _, want := range []string{"retry_in=10ms", "retry_in=20ms", "retry_in=25ms"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log does not contain %q:\n%s", want, logs)
		}
	}

	if duration := time.Since(start); duration >= 1*time.Second {
		t.Errorf("expected dial time to be less than 1 second, got %v", duration)
	}
}

func TestDialStopsWhenContextIsDone(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Without ctx, Dial would wait 1s after the first failure.
	start := time.Now()
	_, err := Dial(ctx, deadURL, WithAttempts(100), WithBackoff(time.Second, time.Second))
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("Dial took %v, want under 500ms", d)
	}
}
