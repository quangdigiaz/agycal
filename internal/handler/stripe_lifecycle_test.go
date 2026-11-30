// Author: Devin (Devin)
package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPaidCancelledBooking_refundsWithoutConfirmation(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			h, database, _ := newRefundTestSetup(t)
			var logs bytes.Buffer
			h.logger = slog.New(slog.NewTextHandler(&logs, nil))
			if _, err := database.Exec(`UPDATE event_types SET price_cents=5000, currency='usd' WHERE id='et-pay'; UPDATE bookings SET status='cancelled', payment_status='pending', payment_session_id='cs_expected' WHERE id='b-pay'`); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			refundTestClient(t, h, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if fail {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, _ = w.Write([]byte(`{"id":"re_test"}`))
			})
			h.confirmPaidBooking(context.Background(), "b-pay", "cs_expected", "pi_test_123", 5000, "usd")
			h.confirmPaidBooking(context.Background(), "b-pay", "cs_expected", "pi_test_123", 5000, "usd")
			var status, payment string
			if err := database.QueryRow(`SELECT status,payment_status FROM bookings WHERE id='b-pay'`).Scan(&status, &payment); err != nil {
				t.Fatal(err)
			}
			want := "refunded"
			if fail {
				want = "paid"
			}
			if status != "cancelled" || payment != want || calls.Load() != 1 {
				t.Fatalf("status=%s payment=%s refunds=%d; want cancelled, %s, 1", status, payment, calls.Load(), want)
			}
			// This fixture has no organizer. Reaching confirmation reconstruction would log this error.
			if strings.Contains(logs.String(), "load confirmation input") {
				t.Fatal("cancelled payment entered confirmation dispatch path")
			}
		})
	}
}

func TestPaidReturn_verifiesSessionBeforeConversion(t *testing.T) {
	h, database, _ := newRefundTestSetup(t)
	if _, err := database.Exec(`UPDATE event_types SET price_cents=9000,currency='eur' WHERE id='et-pay'; UPDATE bookings SET payment_status='pending',payment_session_id='cs_test_return',checkout_expected_amount=5000,checkout_expected_currency='usd' WHERE id='b-pay'`); err != nil {
		t.Fatal(err)
	}
	refundTestClient(t, h, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"cs_test_return","payment_status":"paid","payment_intent":"pi_return","amount_total":5000,"currency":"usd","metadata":{"booking_id":"b-pay"}}`))
	})
	req := httptest.NewRequest(http.MethodGet, "/book/et-pay?paid=1&session_id=cs_test_return", nil)
	req.SetPathValue("slug", "et-pay")
	rec := httptest.NewRecorder()
	h.BookPage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.Join(strings.Fields(rec.Body.String()), " "), "var _paidAmount = 5000 / 100") {
		t.Fatalf("verified return missing paid amount: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ga4Convert(true, _paidAmount") {
		t.Fatal("verified return missing conversion")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("paid return must not be cached")
	}
}

func TestCheckoutPayment_priceSnapshot(t *testing.T) {
	h, database, _ := newRefundTestSetup(t)
	refundTestClient(t, h, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"cs_snapshot","url":"https://checkout.example/session"}`))
	})
	if _, err := h.startBookingCheckout(context.Background(), h.getPaymentProvider(), "b-pay", 5000, "usd", "E", "et-pay", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE event_types SET price_cents=9000, currency='eur' WHERE id='et-pay'`); err != nil {
		t.Fatal(err)
	}
	// The new event price must not authorize a different charge for this checkout.
	h.confirmPaidBooking(context.Background(), "b-pay", "cs_snapshot", "pi_wrong", 9000, "eur")
	var before string
	if err := database.QueryRow(`SELECT payment_status FROM bookings WHERE id='b-pay'`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != "pending" {
		t.Fatalf("mismatched snapshot accepted: %s", before)
	}
	h.confirmPaidBooking(context.Background(), "b-pay", "cs_snapshot", "pi_snapshot", 5000, "usd")
	var payment string
	if err := database.QueryRow(`SELECT payment_status FROM bookings WHERE id='b-pay'`).Scan(&payment); err != nil {
		t.Fatal(err)
	}
	if payment != "paid" {
		t.Fatalf("payment=%s; want paid at original checkout price", payment)
	}
}
