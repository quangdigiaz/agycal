package handler_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthedJSON_NoStore(t *testing.T) {
	h, database, apiKey, userID := setupWorkspaceWithDB(t)
	rec := httptest.NewRecorder()
	h.RequireAuth(h.ListBookings)(rec, authReq(http.MethodGet, "/v1/bookings", "", apiKey))
	if rec.Code != http.StatusOK {
		t.Fatalf("bookings: status %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("authenticated Cache-Control = %q; want no-store", got)
	}

	seedNoticeEventType(t, database, userID, "cache-public", 0)
	date := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	req := httptest.NewRequest(http.MethodGet, "/v1/event-types/cache-public/slots?from="+date+"&to="+date+"&tz=UTC", nil)
	req.SetPathValue("slug", "cache-public")
	public := httptest.NewRecorder()
	h.GetSlots(public, req)
	if public.Code != http.StatusOK {
		t.Fatalf("slots: status %d: %s", public.Code, public.Body.String())
	}
	if got := public.Header().Get("Cache-Control"); got != "" {
		t.Errorf("public Cache-Control = %q; want unchanged (empty)", got)
	}
}
