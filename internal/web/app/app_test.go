package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vukieuhaihoa/my-go-coffeeshop/cmd/web/config"
	"github.com/vukieuhaihoa/my-go-coffeeshop/internal/web/ui"
	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/logger"
)

func TestRunServesThePage(t *testing.T) {
	cfg := &config.Config{}
	cfg.ProxyURL = "http://localhost:5000"

	var buf bytes.Buffer
	lg, err := logger.NewSlogLogger(&buf, "DEBUG")
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	base := "http://" + lis.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- New(cfg, lg, ui.Files).Run(ctx, lis)
	}()

	tests := []struct {
		name, method, path string
		wantStatus         int
		wantType           string // Content-Type, "" là không kiểm tra
		wantBody           string // một đoạn phải có trong body, "" là không kiểm tra
	}{
		{"page", http.MethodGet, "/", http.StatusOK, "text/html; charset=utf-8", "static/js/script.js"},
		{"script", http.MethodGet, "/static/js/script.js", http.StatusOK, "text/javascript; charset=utf-8", "initApp"},
		{"image", http.MethodGet, "/static/img/LATTE.png", http.StatusOK, "image/png", ""},
		{"config", http.MethodGet, "/api/config", http.StatusOK, "application/json", `{"proxyUrl":"http://localhost:5000"}`},
		{"missing file", http.MethodGet, "/static/img/PHO.png", http.StatusNotFound, "", ""},
		{"go source is not served", http.MethodGet, "/ui.go", http.StatusNotFound, "", ""},
		{"post", http.MethodPost, "/", http.StatusMethodNotAllowed, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(ctx, tt.method, base+tt.path, http.NoBody)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				t.Fatalf("failed to read body: %v", err)
			}

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if got := resp.Header.Get("Content-Type"); tt.wantType != "" && got != tt.wantType {
				t.Errorf("Content-Type = %q, want %q", got, tt.wantType)
			}
			if tt.wantBody != "" && !strings.Contains(string(body), tt.wantBody) {
				t.Errorf("body does not contain %q:\n%.200s", tt.wantBody, body)
			}
		})
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return in time after context cancellation")
	}
	if !strings.Contains(buf.String(), "msg=bye") {
		t.Errorf("log does not contain msg=bye:\n%s", buf.String())
	}
}
