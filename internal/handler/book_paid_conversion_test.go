package handler_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The ?paid=1 return-from-Stripe path must only fire conversion analytics for a
// REAL Stripe Checkout session (cs_test_/cs_live_) on a paid event — otherwise an
// arbitrary unauthenticated link can pollute the operator's GA4/GTM.
func TestBookPage_paidReturn_conversionGuarded(t *testing.T) {
	h, apiKey, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, apiKey)

	req := httptest.NewRequest(http.MethodGet, "/book/"+slug, nil)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.BookPage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	body := rec.Body.String()

	// The emitted script must contain the session-id shape check and gate the
	// conversion events on it AND on the event actually being paid.
	if !strings.Contains(body, `/^cs_(test|live)_/`) {
		t.Error("booking page missing the Stripe session_id format guard")
	}
	if !strings.Contains(body, `PRICE_CENTS > 0 && /^cs_(test|live)_/.test(_sid)`) {
		t.Error("conversion events are not gated on PRICE_CENTS > 0 + valid session_id")
	}
	// The push/convert calls must live INSIDE the guard, not after it.
	guardIdx := strings.Index(body, `PRICE_CENTS > 0 && /^cs_(test|live)_/.test(_sid)`)
	pushIdx := strings.Index(body, `calnode_booking_confirmed`)
	convIdx := strings.Index(body, `ga4Convert(true`)
	if pushIdx == -1 || convIdx == -1 {
		t.Fatal("booking page missing the paid-return conversion calls")
	}
	if pushIdx < guardIdx || convIdx < guardIdx {
		t.Error("conversion calls appear before the session_id guard — order wrong")
	}
}
