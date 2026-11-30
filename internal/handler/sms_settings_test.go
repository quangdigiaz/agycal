package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/calnode/calnode/internal/secret"
)

// ---------------------------------------------------------------------------
// PATCH /v1/settings/sms — twilio_auth_token must be encrypted at rest
// ---------------------------------------------------------------------------

func TestSMSSettings_TwilioTokenEncryptedAtRest(t *testing.T) {
	h, db, key, _ := setupWorkspaceWithDB(t)

	body := `{"provider":"twilio","twilio_auth_token":"twilio-secret-123"}`
	req := authReq(http.MethodPatch, "/v1/settings/sms", body, key)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.UpdateSMSSettings)(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("got %d; want 200 — %s", rec.Code, rec.Body.String())
	}

	// Plaintext column must be blank; the token lives in sms_twilio_token_enc.
	var legacy, enc string
	if err := db.QueryRow(
		`SELECT sms_twilio_token, sms_twilio_token_enc FROM server_settings WHERE id = 1`).
		Scan(&legacy, &enc); err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if legacy != "" {
		t.Errorf("sms_twilio_token = %q; want empty (plaintext must not be stored)", legacy)
	}
	if enc == "" {
		t.Fatal("sms_twilio_token_enc is empty after saving a token")
	}
	if enc == "twilio-secret-123" {
		t.Error("token stored in plaintext; expected ciphertext")
	}
	got, err := secret.Decrypt([32]byte{}, enc)
	if err != nil {
		t.Fatalf("decrypt sms_twilio_token_enc: %v", err)
	}
	if got != "twilio-secret-123" {
		t.Errorf("decrypted token = %q; want twilio-secret-123", got)
	}
}

func TestSMSSettings_GetNeverReturnsTokenValue(t *testing.T) {
	h, _, key, _ := setupWorkspaceWithDB(t)

	patch := authReq(http.MethodPatch, "/v1/settings/sms",
		`{"provider":"twilio","twilio_auth_token":"do-not-echo"}`, key)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.UpdateSMSSettings)(rec, patch)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: got %d — %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if has, _ := resp["has_twilio_token"].(bool); !has {
		t.Error("has_twilio_token = false after saving a token; want true")
	}
	if _, exists := resp["twilio_auth_token"]; exists {
		t.Error("GET response contains twilio_auth_token; token must be write-only")
	}
	if v, ok := resp["sms_twilio_token"]; ok {
		t.Errorf("GET response leaks token value %v", v)
	}
}

func TestSMSSettings_ClearTwilioToken(t *testing.T) {
	h, db, key, _ := setupWorkspaceWithDB(t)

	set := authReq(http.MethodPatch, "/v1/settings/sms", `{"twilio_auth_token":"abc"}`, key)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.UpdateSMSSettings)(rec, set)
	if rec.Code != http.StatusOK {
		t.Fatalf("set: got %d — %s", rec.Code, rec.Body.String())
	}

	// An explicit empty string clears the stored secret.
	clear := authReq(http.MethodPatch, "/v1/settings/sms", `{"twilio_auth_token":""}`, key)
	rec2 := httptest.NewRecorder()
	h.RequireAuth(h.UpdateSMSSettings)(rec2, clear)
	if rec2.Code != http.StatusOK {
		t.Fatalf("clear: got %d — %s", rec2.Code, rec2.Body.String())
	}
	var enc string
	db.QueryRow(`SELECT sms_twilio_token_enc FROM server_settings WHERE id = 1`).Scan(&enc)
	if enc != "" {
		t.Errorf("sms_twilio_token_enc = %q after clearing; want empty", enc)
	}
}

// ---------------------------------------------------------------------------
// PATCH /v1/settings/sms — webhook_url SSRF validation
// ---------------------------------------------------------------------------

func TestSMSSettings_WebhookURLValidated(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want int
	}{
		{"cloud metadata address rejected", "http://169.254.169.254/latest/meta-data", http.StatusBadRequest},
		{"loopback rejected", "http://127.0.0.1:8080/hook", http.StatusBadRequest},
		{"rfc1918 rejected", "http://10.0.0.5/hook", http.StatusBadRequest},
		{"public https ok", "https://93.184.216.34/hook", http.StatusOK}, // IP literal — no DNS needed
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _, key, _ := setupWorkspaceWithDB(t)
			body := `{"provider":"webhook","webhook_url":"` + tc.url + `"}`
			req := authReq(http.MethodPatch, "/v1/settings/sms", body, key)
			rec := httptest.NewRecorder()
			h.RequireAuth(h.UpdateSMSSettings)(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%s: got %d; want %d — %s", tc.url, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
