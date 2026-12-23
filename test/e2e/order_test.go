// Package e2e tests the whole system the way the shop page uses it: over HTTP, through the proxy.
// It needs every service running (docker compose up -d --build) and E2E_WEB_URL set.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// order is the part of an order this test reads, in the JSON the proxy sends to the browser.
type order struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	LineItems []struct {
		ItemType string `json:"itemType"`
		Status   string `json:"status"`
	} `json:"lineItems"`
}

func TestOrderFromThePageIsFulfilled(t *testing.T) {
	web := os.Getenv("E2E_WEB_URL")
	if web == "" {
		t.Skip("E2E_WEB_URL not set; start the system and set E2E_WEB_URL=http://localhost:8888")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Like the page: ask the web service where the proxy is.
	var cfg struct {
		ProxyURL string `json:"proxyUrl"`
	}
	resp, body := send(ctx, t, http.MethodGet, web+"/api/config", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/config: status %d, body %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatalf("decode page config: %v", err)
	}
	proxy := cfg.ProxyURL
	origin := strings.TrimSuffix(web, "/")

	// 2. Like the browser before a POST with JSON: the preflight must allow the page's origin.
	resp, _ = send(ctx, t, http.MethodOptions, proxy+"/v1/api/orders", nil, map[string]string{
		"Origin":                        origin,
		"Access-Control-Request-Method": http.MethodPost,
	})
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("preflight: Access-Control-Allow-Origin = %q, want %q (is %s in the proxy's CORS_ALLOWED_ORIGINS?)", got, origin, origin)
	}

	// 3. Place an order with a drink and a food.
	placed := struct {
		OrderID string `json:"orderId"`
	}{}
	resp, body = send(ctx, t, http.MethodPost, proxy+"/v1/api/orders", []byte(`{
		"orderSource": "ORDER_SOURCE_WEB",
		"location": "LOCATION_ATLANTA",
		"baristaItems": [{"itemType": "LATTE"}],
		"kitchenItems": [{"itemType": "CROISSANT"}]
	}`), map[string]string{"Origin": origin, "Content-Type": "application/json"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("place order: status %d, body %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &placed); err != nil || placed.OrderID == "" {
		t.Fatalf("place order: no order ID in %s (err %v)", body, err)
	}
	start := time.Now()

	// 4. Wait for the effect: the barista and the kitchen both finish, so the order is fulfilled.
	for {
		got, ok := findOrder(ctx, t, proxy, placed.OrderID)
		if ok && got.Status == "ORDER_STATUS_FULFILLED" {
			t.Logf("order %s fulfilled after %s", got.ID, time.Since(start).Round(100*time.Millisecond))
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("order %s not fulfilled in time, last seen: %+v (found=%v)", placed.OrderID, got, ok)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// findOrder looks for the order among the latest ones.
func findOrder(ctx context.Context, t *testing.T, proxy, id string) (order, bool) {
	t.Helper()
	var list struct {
		Orders []order `json:"orders"`
	}
	resp, body := send(ctx, t, http.MethodGet, proxy+"/v1/api/orders?limit=20", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list orders: status %d, body %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode orders: %v", err)
	}
	for _, o := range list.Orders {
		if o.ID == id {
			return o, true
		}
	}
	return order{}, false
}

// send makes one HTTP request and returns the response with its whole body.
// gosec warns that the URL comes from outside the program (G704, SSRF). Here that is the point:
// the test calls the system that E2E_WEB_URL names.
//
//nolint:gosec // G704: the URL comes from E2E_WEB_URL on purpose
func send(ctx context.Context, t *testing.T, method, url string, body []byte, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body of %s %s: %v", method, url, err)
	}
	return resp, b
}
