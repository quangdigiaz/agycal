package handler_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBookPage_paidReturn_conversionGuarded(t *testing.T) {
	h, apiKey, _ := setupWorkspace(t)
	slug, _ := seedEventTypeHTTP(t, h, apiKey)
	req := httptest.NewRequest(http.MethodGet, "/book/"+slug+"?paid=1&session_id=cs_live_fake", nil)
	req.SetPathValue("slug", slug)
	rec := httptest.NewRecorder()
	h.BookPage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d; want 200", rec.Code)
	}
	// The paid-return block is separate from the ordinary form-submit conversion.
	body := rec.Body.String()
	start := strings.Index(body, "var params = new URLSearchParams")
	if start < 0 {
		t.Fatal("missing paid-return block")
	}
	end := strings.Index(body[start:], "const cardEl")
	if end < 0 {
		t.Fatal("missing paid-return block end")
	}
	block := body[start : start+end]
	if strings.Contains(block, "calnodePush('calnode_booking_confirmed'") || strings.Contains(block, "ga4Convert(true") {
		t.Fatal("unverified paid return emits conversion calls")
	}
}
