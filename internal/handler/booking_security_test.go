// Tác giả: Devin (Devin) · Cập nhật: 2026-11-30
package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/payments"
)

func mustExec(t *testing.T, database *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := database.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestListBookings_HostNoteWatcherHidden(t *testing.T) {
	h, database, owner := newRefundTestSetup(t)
	mustExec(t, database, `INSERT INTO users (id,email,name,iana_timezone) VALUES ('watch','watch@example.com','Watcher','UTC')`)
	mustExec(t, database, `INSERT INTO event_type_watchers (event_type_id,user_id) VALUES ('et-pay','watch')`)
	mustExec(t, database, `UPDATE bookings SET host_note='private', guest_note='public' WHERE id='b-pay'`)
	for _, id := range []string{"watch", owner} {
		req := httptest.NewRequest(http.MethodGet, "/v1/bookings", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, AuthUser{ID: id}))
		rec := httptest.NewRecorder()
		h.ListBookings(rec, req)
		if rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Items []struct {
				HostNote  string `json:"host_note"`
				GuestNote string `json:"guest_note"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 1 {
			t.Fatalf("list: %s", rec.Body.String())
		}
		want := ""
		if id == owner {
			want = "private"
		}
		if out.Items[0].HostNote != want || out.Items[0].GuestNote != "public" {
			t.Fatalf("notes for %s: %+v", id, out.Items)
		}
	}
}

func TestTroubleshoot_WatcherSeesAggregateOnly(t *testing.T) {
	h, database, owner := newRefundTestSetup(t)
	mustExec(t, database, `INSERT INTO users (id,email,name,iana_timezone) VALUES ('watch','watch@example.com','Watcher','UTC'),('host','other@example.com','Other','UTC')`)
	mustExec(t, database, `INSERT INTO event_type_watchers (event_type_id,user_id) VALUES ('et-pay','watch')`)
	mustExec(t, database, `INSERT INTO event_type_hosts (id,event_type_id,user_id,role) VALUES ('h1','et-pay',?,'required'),('h2','et-pay','host','required')`, owner)
	mustExec(t, database, `UPDATE event_types SET max_future_days=0, min_notice_minutes=0 WHERE id='et-pay'`)
	date := time.Now().UTC().AddDate(0, 0, 7)
	ds := date.Format("2006-01-02")
	mustExec(t, database, `UPDATE bookings SET start_at=?,end_at=? WHERE id='b-pay'`, ds+"T10:00:00Z", ds+"T10:30:00Z")
	mustExec(t, database, `INSERT INTO booking_hosts (id,booking_id,user_id,is_primary) VALUES ('bh','b-pay',?,1)`, owner)
	mustExec(t, database, `INSERT INTO booking_hosts (id,booking_id,user_id,is_primary) VALUES ('bh2','b-pay','host',0)`)
	for _, id := range []string{owner, "host"} {
		mustExec(t, database, `INSERT INTO availability_rules (id,user_id,day_of_week,start_time,end_time) VALUES (?,?,?,'09:00','17:00')`, "rule-"+id, id, int(date.Weekday()))
	}
	for _, viewer := range []string{"watch", "host", owner} {
		req := httptest.NewRequest(http.MethodGet, "/v1/event-types/et-pay/troubleshoot?date="+ds, nil)
		req.SetPathValue("slug", "et-pay")
		req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, AuthUser{ID: viewer, IsAdmin: viewer == owner}))
		rec := httptest.NewRecorder()
		h.TroubleshootSlots(rec, req)
		if rec.Code != 200 {
			t.Fatalf("troubleshoot: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Hosts []struct {
				ID, Timezone string
				WeeklyRules  []string `json:"weekly_rules"`
				Override     any
				Busy         []any
				WorkWindows  []any `json:"work_windows"`
			}
			Slots []any
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Hosts) != 2 || len(out.Slots) == 0 {
			t.Fatalf("missing aggregates: %s", rec.Body.String())
		}
		for _, hd := range out.Hosts {
			visible := viewer == owner || viewer == hd.ID
			if visible {
				if len(hd.Busy) == 0 || len(hd.WeeklyRules) == 0 || hd.Timezone == "" {
					t.Fatalf("own/owner detail missing: %+v", hd)
				}
			} else if len(hd.Busy) != 0 || len(hd.WeeklyRules) != 0 || hd.Timezone != "" || hd.Override != nil {
				t.Fatalf("private detail exposed: %+v", hd)
			}
			if visible && len(hd.WorkWindows) == 0 {
				t.Fatal("work windows missing")
			}
			if !visible && len(hd.WorkWindows) != 0 {
				t.Fatalf("work windows exposed to non-privileged viewer: %+v", hd)
			}
		}
	}
}

func TestPaidBooking_RefusesCheckoutWithoutWebhookSecret(t *testing.T) {
	h, database, owner := newRefundTestSetup(t)
	p, err := payments.NewStripe("sk_test_x", "", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("checkout must not contact Stripe")
		w.WriteHeader(500)
	}))
	defer srv.Close()
	p.SetAPIBase(srv.URL)
	h.SetPaymentProvider(p)
	mustExec(t, database, `UPDATE event_types SET price_cents=5000,currency='usd',max_future_days=0,min_notice_minutes=0 WHERE id='et-pay'`)
	mustExec(t, database, `INSERT INTO event_type_hosts (id,event_type_id,user_id,role) VALUES ('host','et-pay',?,'required')`, owner)
	start := time.Now().UTC().AddDate(0, 0, 7).Truncate(24 * time.Hour).Add(10 * time.Hour)
	mustExec(t, database, `INSERT INTO availability_rules (id,user_id,day_of_week,start_time,end_time) VALUES ('rule',?,?,'09:00','17:00')`, owner, int(start.Weekday()))
	body := `{"event_type_slug":"et-pay","start_at":"` + start.Format(time.RFC3339) + `","name":"Booker","email":"booker@example.com","timezone":"UTC"}`
	rec := httptest.NewRecorder()
	h.CreateBooking(rec, httptest.NewRequest(http.MethodPost, "/v1/bookings", strings.NewReader(body)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("checkout status: %d %s", rec.Code, rec.Body.String())
	}
	var active int
	if err := database.QueryRow(`SELECT COUNT(*) FROM bookings WHERE id!='b-pay' AND status!='cancelled'`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatal("unavailable checkout left an active hold")
	}
	if _, err := h.startBookingCheckout(context.Background(), p, "b-pay", 5000, "usd", "E", "et-pay", "a@example.com"); err == nil {
		t.Fatal("checkout accepted without webhook secret")
	}
}

func TestConfirmPaidBooking_AmountMismatch(t *testing.T) {
	h, database, _ := newRefundTestSetup(t)
	mustExec(t, database, `UPDATE event_types SET price_cents=5000,currency='usd' WHERE id='et-pay'`)
	mustExec(t, database, `UPDATE bookings SET payment_status='pending',payment_session_id='cs_expected',payment_ref='' WHERE id='b-pay'`)
	for _, tc := range []struct {
		name, session, currency string
		amount                  int64
	}{
		{"amount", "cs_expected", "usd", 1}, {"currency", "cs_expected", "eur", 5000}, {"session", "cs_other", "usd", 5000}, {"empty session", "", "usd", 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.confirmPaidBooking(context.Background(), "b-pay", tc.session, "pi_bad", tc.amount, tc.currency)
			var status string
			if err := database.QueryRow(`SELECT payment_status FROM bookings WHERE id='b-pay'`).Scan(&status); err != nil {
				t.Fatal(err)
			}
			if status != "pending" {
				t.Fatalf("mismatch marked %s", status)
			}
		})
	}
}

func TestCreateBookingForSlug_GuestNoteCap(t *testing.T) {
	h, _, _ := newRefundTestSetup(t)
	_, err := h.createBookingForSlug(context.Background(), "et-pay", time.Now().Add(48*time.Hour), booking.Attendee{Email: "a@example.com"}, nil, strings.Repeat("x", 4001))
	if err == nil || err.Error() != "note is too long (max 4000 characters)" {
		t.Fatalf("error: %v", err)
	}
	for _, phone := range []string{"garbage", strings.Repeat("1", 41)} {
		_, err = h.createBookingForSlug(context.Background(), "et-pay", time.Now().Add(48*time.Hour), booking.Attendee{Email: "a@example.com", Phone: phone}, nil, "")
		if err == nil || err.Error() != "invalid telephone number" {
			t.Fatalf("phone error: %v", err)
		}
	}
}
