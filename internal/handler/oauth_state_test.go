package handler_test

import (
	"database/sql"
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
// and returns the encrypted state parameter from the provider redirect plus the
// browser-binding link cookie the connect response sets.
func stateFromConnect(t *testing.T, h *handler.Handler, apiKey, sessionCookie string) (string, *http.Cookie) {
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
	var link *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "calnode_oauth_link" {
			link = c
		}
	}
	if link == nil || link.Value == "" {
		t.Fatal("connect did not set the calnode_oauth_link cookie")
	}
	if !link.HttpOnly {
		t.Error("link cookie must be HttpOnly")
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	st := loc.Query().Get("state")
	if st == "" {
		t.Fatal("redirect Location has no state param")
	}
	return st, link
}

func calendarCallback(h *handler.Handler, state, sessionCookie string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	u := "/v1/calendar/callback?state=" + url.QueryEscape(state)
	req := httptest.NewRequest(http.MethodGet, u, nil)
	if sessionCookie != "" {
		req.AddCookie(&http.Cookie{Name: "calnode_session", Value: sessionCookie})
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.CalendarCallback(rec, req)
	return rec
}

// TestOAuthState_SingleUse: a minted state validates once; replaying the exact
// same encrypted blob is rejected because the nonce row was consumed.
func TestOAuthState_SingleUse(t *testing.T) {
	h, _, apiKey, _ := newHandlerWithGCal(t)
	state, link := stateFromConnect(t, h, apiKey, "")

	// First use: state is accepted — the callback burns the nonce and reaches the
	// missing-code check (no ?code= param), so the failure is "missing code",
	// not "invalid or expired state".
	first := calendarCallback(h, state, "", link)
	if first.Code != http.StatusBadRequest || !strings.Contains(first.Body.String(), "missing code") {
		t.Fatalf("first callback = %d %q; want 400 'missing code' (state accepted)",
			first.Code, first.Body.String())
	}

	// Replay: nonce consumed → invalid state.
	second := calendarCallback(h, state, "", link)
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

// TestOAuthState_APIKeyConnectNoCookieRejected: an API-key-initiated connect is
// bound to the link cookie set on the connect response. A callback arriving
// with neither that cookie nor the initiating session — e.g. a victim's browser
// that was handed only the connect URL — must be rejected (the connect-CSRF
// case; previously the bearer state passed).
func TestOAuthState_APIKeyConnectNoCookieRejected(t *testing.T) {
	h, _, apiKey, _ := newHandlerWithGCal(t)
	state, _ := stateFromConnect(t, h, apiKey, "")

	rec := calendarCallback(h, state, "") // no session, no link cookie
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("cookie-less callback = %d %q; want 400 'invalid or expired state'",
			rec.Code, rec.Body.String())
	}
}

// TestOAuthState_APIKeyConnectForeignSessionRejected: the callback arrives on a
// DIFFERENT valid session and without the link cookie. Even a logged-in victim
// must not complete a flow they did not initiate.
func TestOAuthState_APIKeyConnectForeignSessionRejected(t *testing.T) {
	h, database, apiKey := twoUserGCalSetup(t)
	victimSess := seedSessionID(t, database, "sess-victim", "user-b")

	state, _ := stateFromConnect(t, h, apiKey, "")

	rec := calendarCallback(h, state, victimSess) // victim's session, no link cookie
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("foreign-session callback = %d %q; want 400 'invalid or expired state'",
			rec.Code, rec.Body.String())
	}
}

// TestOAuthState_LinkCookieAccepted: the browser holding the link cookie —
// and no session at all — completes the flow it started.
func TestOAuthState_LinkCookieAccepted(t *testing.T) {
	h, _, apiKey, _ := newHandlerWithGCal(t)
	state, link := stateFromConnect(t, h, apiKey, "")

	rec := calendarCallback(h, state, "", link)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "missing code") {
		t.Fatalf("cookie-bound callback = %d %q; want 400 'missing code' (state accepted)",
			rec.Code, rec.Body.String())
	}
}

// TestOAuthState_WrongLinkCookieRejected: a link cookie from a different
// connect attempt does not satisfy this state's binding.
func TestOAuthState_WrongLinkCookieRejected(t *testing.T) {
	h, _, apiKey, _ := newHandlerWithGCal(t)
	state, _ := stateFromConnect(t, h, apiKey, "")
	_, otherLink := stateFromConnect(t, h, apiKey, "")

	rec := calendarCallback(h, state, "", otherLink)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("wrong-cookie callback = %d %q; want 400 'invalid or expired state'",
			rec.Code, rec.Body.String())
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
// twoUserGCalSetup builds a handler with a registered Google provider, a
// bootstrapped owner (user A), and a second user "user-b". Returns the handler,
// the database, and owner A's API key.
func twoUserGCalSetup(t *testing.T) (*handler.Handler, *sql.DB, string) {
	t.Helper()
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
		APIKey string `json:"api_key"`
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(srec.Body.Bytes(), &setup); err != nil {
		t.Fatalf("setup decode: %v", err)
	}
	seedRoleUser(t, database, "user-b", "b@example.com", 0, 0, "")
	return h, database, setup.APIKey
}

func TestOAuthState_WrongUser(t *testing.T) {
	h, database, _ := twoUserGCalSetup(t)
	var ownerID string
	if err := database.QueryRow(`SELECT id FROM users WHERE email = 'a@example.com'`).Scan(&ownerID); err != nil {
		t.Fatalf("owner lookup: %v", err)
	}
	sessA := seedSessionID(t, database, "sess-a", ownerID)
	sessB := seedSessionID(t, database, "sess-b", "user-b")

	// A initiates connect from their session; the state binds to sess-a.
	state, _ := stateFromConnect(t, h, "", sessA)

	// Callback arriving on B's valid session is rejected.
	rec := calendarCallback(h, state, sessB)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid or expired state") {
		t.Fatalf("cross-session callback = %d %q; want 400 'invalid or expired state'",
			rec.Code, rec.Body.String())
	}
}

// TestOAuthState_SessionOrLinkCookie_Either: a connect minted inside session A
// also records a link cookie; a callback presenting EITHER binding is accepted
// (the browser that initiated typically holds both).
func TestOAuthState_SessionOrLinkCookie_Either(t *testing.T) {
	h, database, _ := twoUserGCalSetup(t)
	var ownerID string
	if err := database.QueryRow(`SELECT id FROM users WHERE email = 'a@example.com'`).Scan(&ownerID); err != nil {
		t.Fatalf("owner lookup: %v", err)
	}
	sessA := seedSessionID(t, database, "sess-a", ownerID)

	state, _ := stateFromConnect(t, h, "", sessA)

	// Session binding alone (link cookie lost, e.g. a stricter cookie jar).
	rec := calendarCallback(h, state, sessA)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "missing code") {
		t.Fatalf("session-only callback = %d %q; want 400 'missing code'", rec.Code, rec.Body.String())
	}
}
