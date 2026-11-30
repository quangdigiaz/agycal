package handler_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/handler"
)

// createKeyReq drives CreateAPIKey through RequireAuth. cookie authenticates via
// session; apiKey authenticates via X-API-Key when cookie is empty.
func createKeyReq(h *handler.Handler, body, apiKey, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/api-keys", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		r.Header.Set("X-API-Key", apiKey)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "calnode_session", Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.RequireAuth(h.CreateAPIKey)(rec, r)
	return rec
}

// seedAPIKeyRow inserts an api_keys row whose key_hash is the SHA-256 of rawKey —
// the same hash RequireAuth computes — so rawKey authenticates end-to-end.
func seedAPIKeyRow(t *testing.T, database *sql.DB, id, userID, rawKey string) {
	t.Helper()
	if _, err := database.Exec(
		`INSERT INTO api_keys (id,user_id,name,key_hash,created_at) VALUES (?,?,'t',?,'2024-01-01')`,
		id, userID, sha256HexForTest(rawKey)); err != nil {
		t.Fatalf("seed api key %s: %v", id, err)
	}
}

func countAPIKeys(t *testing.T, database *sql.DB, userID string) int {
	t.Helper()
	var n int
	if err := database.QueryRow(`SELECT COUNT(*) FROM api_keys WHERE user_id = ?`, userID).Scan(&n); err != nil {
		t.Fatalf("count api keys: %v", err)
	}
	return n
}

// requireAuthStatus exercises RequireAuth exactly as a real request would.
func requireAuthStatus(h *handler.Handler, apiKey string) int {
	r := httptest.NewRequest(http.MethodGet, "/v1/users/me", nil)
	if apiKey != "" {
		r.Header.Set("X-API-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	h.RequireAuth(h.GetMe)(rec, r)
	return rec.Code
}

// ---------------------------------------------------------------------------
// Re-authentication to mint keys
// ---------------------------------------------------------------------------

// Minting a key is a credential-creating action, so an account with a password
// must prove it again — a stolen session alone must not mint a key that
// outlives every recovery path.
func TestCreateAPIKey_passwordAccountRequiresCurrentPassword(t *testing.T) {
	h, database := newTestHandlerDB(t)
	seedPasswordUser(t, database, "u1", "a@example.com", "oldpassword", 1)
	caller := seedSessionID(t, database, "sess-caller", "u1")

	rec := createKeyReq(h, `{"name":"ci"}`, "", caller)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing current_password: status = %d; want 400 — %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "current_password") {
		t.Errorf("body should name the missing field — %s", rec.Body.String())
	}
	if n := countAPIKeys(t, database, "u1"); n != 0 {
		t.Errorf("api keys = %d; want 0 (nothing minted)", n)
	}
}

func TestCreateAPIKey_wrongCurrentPasswordForbidden(t *testing.T) {
	h, database := newTestHandlerDB(t)
	seedPasswordUser(t, database, "u1", "a@example.com", "oldpassword", 1)
	caller := seedSessionID(t, database, "sess-caller", "u1")

	rec := createKeyReq(h, `{"name":"ci","current_password":"not-the-password"}`, "", caller)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong current_password: status = %d; want 403 — %s", rec.Code, rec.Body.String())
	}
	if n := countAPIKeys(t, database, "u1"); n != 0 {
		t.Errorf("api keys = %d; want 0 (nothing minted)", n)
	}
}

func TestCreateAPIKey_correctCurrentPasswordMints(t *testing.T) {
	h, database := newTestHandlerDB(t)
	seedPasswordUser(t, database, "u1", "a@example.com", "oldpassword", 1)
	caller := seedSessionID(t, database, "sess-caller", "u1")

	rec := createKeyReq(h, `{"name":"ci","current_password":"oldpassword"}`, "", caller)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; want 201 — %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(resp.Key, "cno_") {
		t.Errorf("key = %q; want cno_ prefix", resp.Key)
	}
	if code := requireAuthStatus(h, resp.Key); code != http.StatusOK {
		t.Errorf("minted key auth: status = %d; want 200", code)
	}
}

// A passwordless account (pure OAuth / magic-link) has no password to prove —
// its authenticated session IS its credential, so the field is not required.
func TestCreateAPIKey_passwordlessAccountNeedsNoPassword(t *testing.T) {
	h, database := newTestHandlerDB(t)
	if _, err := database.Exec(
		`INSERT INTO users (id,email,name,iana_timezone,is_admin,email_login) VALUES ('u1','a@example.com','T','UTC',0,0)`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	caller := seedSessionID(t, database, "sess-caller", "u1")

	rec := createKeyReq(h, `{"name":"ci"}`, "", caller)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; want 201 — %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------
// API keys die with every credential-recovery path
// ---------------------------------------------------------------------------

// The headline regression: a key minted under a temporarily-compromised session
// must not survive the recovery that closes the compromise.
func TestPasswordResetRevokesAPIKeys(t *testing.T) {
	h, database := newTestHandlerDB(t)
	seedPasswordUser(t, database, "u1", "a@example.com", "oldpassword", 1)
	caller := seedSessionID(t, database, "sess-caller", "u1")

	// Mint a key the way the UI does — session + current password.
	rec := createKeyReq(h, `{"name":"minted","current_password":"oldpassword"}`, "", caller)
	if rec.Code != http.StatusCreated {
		t.Fatalf("mint: status = %d — %s", rec.Code, rec.Body.String())
	}
	var minted struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &minted); err != nil {
		t.Fatalf("decode minted key: %v", err)
	}
	if code := requireAuthStatus(h, minted.Key); code != http.StatusOK {
		t.Fatalf("pre-reset: minted key auth = %d; want 200", code)
	}

	seedResetToken(t, database, "restok", "u1", time.Now().Add(time.Hour))
	reset := httptest.NewRecorder()
	h.ResetPassword(reset, resetReq("restok", "newpassword1"))
	if reset.Code != http.StatusOK {
		t.Fatalf("reset: status = %d — %s", reset.Code, reset.Body.String())
	}

	if code := requireAuthStatus(h, minted.Key); code != http.StatusUnauthorized {
		t.Errorf("post-reset: minted key auth = %d; want 401", code)
	}
	if n := countAPIKeys(t, database, "u1"); n != 0 {
		t.Errorf("api keys left = %d; want 0", n)
	}
}

func TestChangePasswordRevokesAPIKeys(t *testing.T) {
	h, database := newTestHandlerDB(t)
	seedPasswordUser(t, database, "u1", "a@example.com", "oldpassword", 1)
	caller := seedSessionID(t, database, "sess-caller", "u1")
	seedAPIKeyRow(t, database, "k1", "u1", "stolen-key")

	body := `{"current_password":"oldpassword","new_password":"newpassword1"}`
	r := httptest.NewRequest(http.MethodPost, "/v1/users/me/password", strings.NewReader(body))
	r.AddCookie(&http.Cookie{Name: "calnode_session", Value: caller})
	rec := httptest.NewRecorder()
	h.RequireAuth(h.ChangePassword)(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("change password: %d — %s", rec.Code, rec.Body.String())
	}
	if code := requireAuthStatus(h, "stolen-key"); code != http.StatusUnauthorized {
		t.Errorf("post-change: stolen key auth = %d; want 401", code)
	}
	if n := countAPIKeys(t, database, "u1"); n != 0 {
		t.Errorf("api keys left = %d; want 0", n)
	}
}

func TestAdminSetPasswordRevokesAPIKeys(t *testing.T) {
	h, database, ownerKey, _ := setupWorkspaceWithDB(t)
	seedRoleUser(t, database, "member-1", "m1@example.com", 0, 0, "member-1-key")

	if code := requireAuthStatus(h, "member-1-key"); code != http.StatusOK {
		t.Fatalf("pre-reset: member key auth = %d; want 200", code)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/users/member-1/password",
		strings.NewReader(`{"password":"adminsetpass1"}`))
	r.SetPathValue("id", "member-1")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-API-Key", ownerKey)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.AdminSetPassword)(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin set password: %d — %s", rec.Code, rec.Body.String())
	}

	if code := requireAuthStatus(h, "member-1-key"); code != http.StatusUnauthorized {
		t.Errorf("post-reset: member key auth = %d; want 401", code)
	}
	if n := countAPIKeys(t, database, "member-1"); n != 0 {
		t.Errorf("member api keys left = %d; want 0", n)
	}
}

// RevokeAllSessions has its own transaction (it keeps the calling session), so
// it cannot inherit the api_keys delete from revokeCredentials — check the row
// goes there too.
func TestRevokeAllSessionsCutsAPIKeysToo(t *testing.T) {
	h, database, ownerKey, _ := setupWorkspaceWithDB(t)
	seedRoleUser(t, database, "member-1", "m1@example.com", 0, 0, "member-1-key")

	rec := revokeAll(h, `{"user_id":"member-1"}`, ownerKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200 — %s", rec.Code, rec.Body.String())
	}
	if code := requireAuthStatus(h, "member-1-key"); code != http.StatusUnauthorized {
		t.Errorf("post-revoke: member key auth = %d; want 401", code)
	}
	if n := countAPIKeys(t, database, "member-1"); n != 0 {
		t.Errorf("member api keys left = %d; want 0", n)
	}
}

// The caller's own key authenticates the request, so a self-revoke via API key
// must also cut the very key that made the call — otherwise a script could
// "revoke everything" and quietly keep its own credential alive.
func TestRevokeAllSessions_selfAPIKeyCallerCutsItsOwnKey(t *testing.T) {
	h, database, _, _ := setupWorkspaceWithDB(t)
	seedRoleUser(t, database, "member-1", "m1@example.com", 0, 0, "member-1-key")

	rec := revokeAll(h, `{"user_id":"member-1"}`, "member-1-key", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200 — %s", rec.Code, rec.Body.String())
	}
	if code := requireAuthStatus(h, "member-1-key"); code != http.StatusUnauthorized {
		t.Errorf("post-revoke: calling key auth = %d; want 401", code)
	}
}
