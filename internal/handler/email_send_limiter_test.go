package handler_test

// Tác giả: Devin (Devin) · Cập nhật: 2026-11-30

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMagicLink_PerDestinationThrottle(t *testing.T) {
	testPerDestinationThrottle(t, false)
}

func TestPasswordReset_PerDestinationThrottle(t *testing.T) {
	testPerDestinationThrottle(t, true)
}

func testPerDestinationThrottle(t *testing.T, reset bool) {
	t.Helper()
	h, db := newTestHandlerDB(t)
	if _, err := db.Exec(`INSERT INTO users (id,email,name,iana_timezone,is_admin,email_login) VALUES ('limited','known@example.com','A','UTC',1,1), ('other','other@example.com','B','UTC',0,1)`); err != nil {
		t.Fatal(err)
	}
	call := h.RequestMagicLink
	table := "magic_link_tokens"
	if reset {
		call = h.RequestPasswordReset
		table = "password_reset_tokens"
	}
	request := func(email string, i int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"email":%q}`, email)))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
		rec := httptest.NewRecorder()
		call(rec, req)
		return rec
	}
	// Known and unknown destinations must have identical status/body histories.
	for i := 0; i < 5; i++ {
		known := "known@example.com"
		unknown := "unknown@example.com"
		if i%2 == 1 {
			known = " KNOWN@EXAMPLE.COM "
			unknown = " UNKNOWN@EXAMPLE.COM "
		}
		a, b := request(known, i), request(unknown, i+10)
		want := http.StatusOK
		if i >= 3 {
			want = http.StatusTooManyRequests
		}
		if a.Code != want || b.Code != want || a.Body.String() != b.Body.String() {
			t.Fatalf("attempt %d: known=%d %s unknown=%d %s; want %d and identical bodies", i+1, a.Code, a.Body, b.Code, b.Body, want)
		}
		if want == http.StatusTooManyRequests && a.Header().Get("Retry-After") == "" {
			t.Fatal("missing Retry-After")
		}
	}
	if rec := request("other@example.com", 20); rec.Code != http.StatusOK {
		t.Fatalf("different destination: %d %s", rec.Code, rec.Body)
	}
	// Wait for all four allowed background sends to mint their tokens before DB
	// cleanup. Throttled attempts must never create additional tokens.
	deadline := time.Now().Add(2 * time.Second)
	for {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 4 {
			break
		}
		if count > 4 || time.Now().After(deadline) {
			t.Fatalf("token rows=%d; want 4", count)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Kinds have independent quotas.
	otherCall := h.RequestPasswordReset
	if reset {
		otherCall = h.RequestMagicLink
	}
	rec := httptest.NewRecorder()
	otherCall(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"email":"unknown@example.com"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("different kind: %d", rec.Code)
	}
}
