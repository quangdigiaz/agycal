package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/calnode/calnode/internal/config"
	"github.com/calnode/calnode/internal/db"
)

// newMux builds the real route table (everything New wires) against an in-memory
// database so the rate-limit mounts on public endpoints can be exercised end to end.
// Background services are left running on the test context like other internal tests do.
func newMux(t *testing.T) http.Handler {
	t.Helper()
	// An unmigrated database is deliberate: the rate limiter fires before the
	// handler, so any handler response (500s on missing tables included) is
	// fine — only the 429 matters. It also keeps this test independent of the
	// migration set.
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	h, _ := New(context.Background(), &config.Config{BaseURL: "http://calnode.test"},
		database, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return h
}

// hammer issues n identical requests and returns the last status code.
func hammer(t *testing.T, h http.Handler, method, target string, n int) int {
	t.Helper()
	var last int
	for i := 0; i < n; i++ {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = "203.0.113.9:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		last = rec.Code
	}
	return last
}

// The calendar OAuth callback shares Zoom's abuse profile (public, provider-redirected,
// unauthenticated) and must be limited the same way: 30/min, then 429.
func TestCalendarCallback_rateLimited(t *testing.T) {
	h := newMux(t)
	if got := hammer(t, h, http.MethodGet, "/v1/calendar/callback", 30); got == http.StatusTooManyRequests {
		t.Fatalf("request 30 already 429; limit should allow 30/min")
	}
	if got := hammer(t, h, http.MethodGet, "/v1/calendar/callback", 1); got != http.StatusTooManyRequests {
		t.Errorf("request 31 = %d, want 429", got)
	}
}

// First-boot setup is public and unauthenticated; without a limiter it is an
// unbounded probe on a once-only endpoint.
func TestSetup_rateLimited(t *testing.T) {
	h := newMux(t)
	hammer(t, h, http.MethodPost, "/v1/setup", 30)
	if got := hammer(t, h, http.MethodPost, "/v1/setup", 1); got != http.StatusTooManyRequests {
		t.Errorf("request 31 = %d, want 429", got)
	}
}

// GET /v1/invites/{token} confirms token validity (and leaks the invitee email) —
// brute-forceable without a cap. It reuses the 20/min invite limiter.
func TestGetInvite_rateLimited(t *testing.T) {
	h := newMux(t)
	hammer(t, h, http.MethodGet, "/v1/invites/some-token", 20)
	if got := hammer(t, h, http.MethodGet, "/v1/invites/some-token", 1); got != http.StatusTooManyRequests {
		t.Errorf("request 21 = %d, want 429", got)
	}
}

// The OAuth authorize endpoints drive the MCP consent flow in the open; 30/min.
func TestOAuthAuthorize_rateLimited(t *testing.T) {
	h := newMux(t)
	hammer(t, h, http.MethodGet, "/oauth/authorize", 30)
	if got := hammer(t, h, http.MethodGet, "/oauth/authorize", 1); got != http.StatusTooManyRequests {
		t.Errorf("GET request 31 = %d, want 429", got)
	}
}
