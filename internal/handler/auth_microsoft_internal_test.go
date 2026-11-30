package handler

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/db"
	"golang.org/x/oauth2"
)

func msTestDB(t *testing.T) (*Handler, *sql.DB) {
	t.Helper()
	database, err := db.Open("sqlite://:memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := db.Migrate(database); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return New(database, slog.Default()), database
}

func seedMSUser(t *testing.T, database *sql.DB, id, email string) {
	t.Helper()
	if _, err := database.Exec(
		`INSERT INTO users (id, email, name, iana_timezone, is_admin) VALUES (?, ?, 'U', 'UTC', 0)`,
		id, email); err != nil {
		t.Fatalf("seed user: %v", err)
	}
}

// fakeIDToken builds an unsigned JWT carrying the given claims — enough for the
// tid extraction, which only decodes the payload.
func fakeIDToken(t *testing.T, claims map[string]any) *oauth2.Token {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	raw := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(payload) + ".sig"
	return (&oauth2.Token{AccessToken: "at", Expiry: time.Now().Add(time.Hour)}).
		WithExtra(map[string]any{"id_token": raw})
}

// graphStub returns an http.Client whose transport answers Graph /me with the
// given JSON body.
func graphStub(body string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fetchIdentityWithStub(t *testing.T, graphBody string, tok *oauth2.Token) *microsoftIdentity {
	t.Helper()
	cfg := &oauth2.Config{ClientID: "cid", ClientSecret: "sec"}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, graphStub(graphBody))
	info, err := fetchMicrosoftIdentity(ctx, cfg, tok)
	if err != nil {
		t.Fatalf("fetchMicrosoftIdentity: %v", err)
	}
	return info
}

// A victim's email presented via the editable `mail` claim while the UPN is a
// guest (#EXT#) shape: the identity must come back with the email marked
// untrusted so resolution cannot match on it.
func TestFetchMicrosoftIdentity_MailOnlyIsUntrusted(t *testing.T) {
	info := fetchIdentityWithStub(t,
		`{"id":"oid-attacker","mail":"victim@example.com","userPrincipalName":"attacker_evil.com#EXT#@res.onmicrosoft.com"}`,
		fakeIDToken(t, map[string]any{"tid": "tid-1"}))
	if info.OID != "oid-attacker" || info.TID != "tid-1" {
		t.Fatalf("identity = %+v; want oid/tid populated", info)
	}
	if info.Email != "victim@example.com" || info.EmailTrusted {
		t.Fatalf("email = %q trusted=%v; want untrusted mail fallback", info.Email, info.EmailTrusted)
	}
}

func TestFetchMicrosoftIdentity_PrefersTrustedUPN(t *testing.T) {
	info := fetchIdentityWithStub(t,
		`{"id":"oid-1","mail":"other@elsewhere.com","userPrincipalName":"User@Example.com"}`,
		fakeIDToken(t, map[string]any{"tid": "tid-1"}))
	if info.Email != "user@example.com" || !info.EmailTrusted {
		t.Fatalf("email = %q trusted=%v; want trusted UPN", info.Email, info.EmailTrusted)
	}
}

// H1 core: attacker's Microsoft account carries victim's local email in the
// editable `mail` claim. With no prior binding the login must NOT resolve to
// the victim — the mail claim is unverified.
func TestFinishMicrosoftLogin_UnverifiedMailDoesNotMatchVictim(t *testing.T) {
	h, database := msTestDB(t)
	seedMSUser(t, database, "u-victim", "victim@example.com")

	req := httptest.NewRequest(http.MethodGet, "/v1/auth/microsoft/callback", nil)
	rec := httptest.NewRecorder()
	h.finishMicrosoftLogin(rec, req, &microsoftIdentity{
		OID: "oid-attacker", TID: "tid-attacker",
		Email: "victim@example.com", EmailTrusted: false,
	})
	if loc := rec.Header().Get("Location"); loc != "/admin/login?error=no_account" {
		t.Fatalf("Location = %q; want /admin/login?error=no_account", loc)
	}
	var bound string
	if err := database.QueryRow(`SELECT COALESCE(microsoft_oid,'') FROM users WHERE id='u-victim'`).Scan(&bound); err != nil {
		t.Fatal(err)
	}
	if bound != "" {
		t.Fatal("attacker oid must not be bound to the victim user")
	}
}

// A bound oid resolves to its user regardless of email claims.
func TestFinishMicrosoftLogin_BoundIdentityWins(t *testing.T) {
	h, database := msTestDB(t)
	seedMSUser(t, database, "u-victim", "victim@example.com")
	if _, err := database.Exec(
		`UPDATE users SET microsoft_oid='oid-victim', microsoft_tid='tid-1' WHERE id='u-victim'`); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/auth/microsoft/callback", nil)
	rec := httptest.NewRecorder()
	h.finishMicrosoftLogin(rec, req, &microsoftIdentity{
		OID: "oid-victim", TID: "tid-1",
		Email: "anything@elsewhere.com", EmailTrusted: false,
	})
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Fatalf("Location = %q; want /admin", loc)
	}
}

// First login with a trusted UPN matching a local, unbound user: log in and
// record the oid+tid binding.
func TestFinishMicrosoftLogin_TrustedUPNFirstLoginBinds(t *testing.T) {
	h, database := msTestDB(t)
	seedMSUser(t, database, "u-victim", "victim@example.com")

	req := httptest.NewRequest(http.MethodGet, "/v1/auth/microsoft/callback", nil)
	rec := httptest.NewRecorder()
	h.finishMicrosoftLogin(rec, req, &microsoftIdentity{
		OID: "oid-victim", TID: "tid-1",
		Email: "victim@example.com", EmailTrusted: true,
	})
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Fatalf("Location = %q; want /admin", loc)
	}
	var oid, tid string
	if err := database.QueryRow(
		`SELECT microsoft_oid, microsoft_tid FROM users WHERE id='u-victim'`).Scan(&oid, &tid); err != nil {
		t.Fatal(err)
	}
	if oid != "oid-victim" || tid != "tid-1" {
		t.Fatalf("binding = %q/%q; want oid-victim/tid-1", oid, tid)
	}
}

// An email claim must never retarget a user already bound to another Microsoft
// identity.
func TestFinishMicrosoftLogin_DifferentlyBoundEmailRejected(t *testing.T) {
	h, database := msTestDB(t)
	seedMSUser(t, database, "u-victim", "victim@example.com")
	if _, err := database.Exec(
		`UPDATE users SET microsoft_oid='oid-real', microsoft_tid='tid-1' WHERE id='u-victim'`); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/auth/microsoft/callback", nil)
	rec := httptest.NewRecorder()
	h.finishMicrosoftLogin(rec, req, &microsoftIdentity{
		OID: "oid-attacker", TID: "tid-1",
		Email: "victim@example.com", EmailTrusted: true,
	})
	if loc := rec.Header().Get("Location"); loc != "/admin/login?error=no_account" {
		t.Fatalf("Location = %q; want /admin/login?error=no_account", loc)
	}
}
