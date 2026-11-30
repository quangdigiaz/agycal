package handler_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/calendar"
	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/gcal"
	"github.com/calnode/calnode/internal/handler"
)

// stateFromConnect drives ConnectCalendar (authenticated by cookie or API key)
// and returns the encrypted state parameter from the provider redirect.
func stateFromConnect(t *testing.T, h *handler.Handler, apiKey, sessionCookie string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/calendar/connect", nil)
	if sessionCookie != "" {
		req.AddCookie(&http.Cookie{Name: "calnode_session", Value: sessionCookie})
	} else {
		req.Header.Set("X-API-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	h.RequireAuth(h.ConnectCalendar)(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("connect status = %d; want 302 — %s", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	st := loc.Query().Get("state")
	if st == "" {
		t.Fatal("redirect Location has no state param")
	}
	return st
}

func calendarCallback(h *handler.Handler, state, sessionCookie string) *httptest.ResponseRecorder {
	u := "/v1/calendar/callback?state=" + url.QueryEscape(state)
	req := httptest.NewRequest(http.MethodGet, u, nil)
	if sessionCookie != "" {
		req.AddCookie(&http.Cookie{Name: "calnode_session", Value: sessionCookie})
	}
	rec := httptest.NewRecorder()
	h.CalendarCallback(rec, req)
	return rec
}

// TestOAuthState_SingleUse: a minted state validates once; replaying the exact
// same encrypted blob is rejected because the nonce row was consumed.
func TestOAuthState_SingleUse(t *testing.T) {
	h, _, apiKey, _ := newHandlerWithGCal(t)
	state := stateFromConnect(t, h, apiKey, "")

	// First use: state is accepted — the callback burns the nonce and reaches the
	// missing-code check (no ?code= param), so the failure is "missing code",
	// not "invalid or expired state".
	first := calendarCallback(h, state, "")
	if first.Code != http.StatusBadRequest || !strings.Contains(first.Body.String(), "missing code") {
		t.Fatalf("first callback = %d %q; want 400 'missing code' (state accepted)",
			first.Code, first.Body.String())
	}

	// Replay: nonce consumed → invalid state.
	second := calendarCallback(h, state, "")
	if second.Code != http.StatusBadRequest || !strings.Contains(second.Body.String(), "invalid or expired state") {
		t.Fatalf("replayed callback = %d %q; want 400 'invalid or expired state'",
			second.Code, second.Body.String())
	}
}

// TestOAuthState_Expired: an encrypted payload with a stale issuedAt fails
// closed even though it decrypts fine.
func TestOAuthState_Expired(t *testing.T) {
	h, gc, _, userID := newHandlerWithGCal(t)
	old := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	payload := "google\x1f" + userID + "\x1fdeadbeefdeadbeefdeadbeefdeadbeef\x1f" + old
	state, err := gc.EncryptState(payload)
	if err != nil {
		t.Fatalf("EncryptState: %v", err)
	}
	rec := calendarCallback(h, state, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("expired callback = %d %q; want 400 'invalid or expired state'", rec.Code, rec.Body.String())
	}
}

// TestOAuthState_LegacyRejected: pre-fix states (provider|userID only, no
// nonce/issuedAt) must fail closed, not silently keep working.
func TestOAuthState_LegacyRejected(t *testing.T) {
	h, gc, _, userID := newHandlerWithGCal(t)
	state, err := gc.EncryptState("google\x1f" + userID)
	if err != nil {
		t.Fatalf("EncryptState: %v", err)
	}
	rec := calendarCallback(h, state, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("legacy callback = %d %q; want 400 'invalid or expired state'", rec.Code, rec.Body.String())
	}
}

// TestOAuthState_WrongUser: a state minted inside session A is rejected when the
// callback arrives on a different authenticated session B (the connect-CSRF
// case: victim's browser completing the attacker's connect flow).
func TestOAuthState_WrongUser(t *testing.T) {
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	h := handler.New(database, slog.Default())
	gc, err := gcal.New(database, "google-client-id", "google-secret",
		"http://localhost:3000/v1/calendar/callback", testGCalKeyHex)
	if err != nil {
		t.Fatalf("gcal.New: %v", err)
	}
	svc := calendar.NewService(database)
	svc.Register(gc)
	h.SetCalendar(svc)

	// Bootstrap workspace owner (user A) + a second user (victim B).
	body := `{"name":"A","email":"a@example.com","timezone":"UTC"}`
	sreq := httptest.NewRequest(http.MethodPost, "/v1/setup", strings.NewReader(body))
	srec := httptest.NewRecorder()
	h.Setup(srec, sreq)
	if srec.Code != http.StatusCreated {
		t.Fatalf("setup: got %d", srec.Code)
	}
	var setup struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(srec.Body.Bytes(), &setup); err != nil {
		t.Fatalf("setup decode: %v", err)
	}
	seedRoleUser(t, database, "user-b", "b@example.com", 0, 0, "")

	sessA := seedSessionID(t, database, "sess-a", setup.UserID)
	sessB := seedSessionID(t, database, "sess-b", "user-b")

	// A initiates connect from their session; the state binds to sess-a.
	state := stateFromConnect(t, h, "", sessA)

	// Callback arriving on B's valid session is rejected.
	rec := calendarCallback(h, state, sessB)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("cross-session callback = %d %q; want 400 'invalid or expired state'",
			rec.Code, rec.Body.String())
	}
}
