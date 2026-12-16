package routing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// relative0 doesn't take thickness (TomTom gives 400), and after an error we don't keep calling
func TestTrafficTileBreaker(t *testing.T) {
	calls, status := 0, http.StatusBadRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.Contains(r.URL.RawQuery, "thickness") {
			t.Errorf("thickness in the request: %s", r.URL.RawQuery)
		}
		w.WriteHeader(status)
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	reset := func() { tilesMu.Lock(); tiles = map[string]tile{}; tilesDownUntil = time.Time{}; tilesMu.Unlock() }
	reset()
	defer reset()
	tt := &TomTom{URL: srv.URL, Key: "k"}
	ctx := context.Background()

	if _, err := tt.TrafficTile(ctx, 12, 1, 1, false); err == nil || errors.Is(err, ErrTilesDown) {
		t.Fatalf("the first error should pass through as is: %v", err)
	}
	for i := 2; i < 30; i++ {
		if _, err := tt.TrafficTile(ctx, 12, i, i, false); !errors.Is(err, ErrTilesDown) {
			t.Fatalf("after a 400 the breaker should hold, got %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d requests went to TomTom after the error, should be 1", calls)
	}
	if time.Until(tilesDownUntil) < 50*time.Minute {
		t.Fatalf("4xx means a long pause, got %v", time.Until(tilesDownUntil))
	}

	reset()
	status = http.StatusServiceUnavailable
	tt.TrafficTile(ctx, 12, 1, 1, false)
	if d := time.Until(tilesDownUntil); d > 3*time.Minute || d <= 0 {
		t.Fatalf("5xx means a short pause, got %v", d)
	}

	reset()
	status = http.StatusOK
	if png, err := tt.TrafficTile(ctx, 12, 1, 1, false); err != nil || string(png) != "png" {
		t.Fatalf("healthy TomTom: %v %q", err, png)
	}
}
