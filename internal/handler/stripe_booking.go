package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/calnode/calnode/internal/payments"
)

// checkoutHoldWindow is how long the slot is held while the booker pays. Stripe requires a
// Checkout session to expire between 30 minutes and 24 hours from creation.
const checkoutHoldWindow = 31 * time.Minute

// startBookingCheckout creates a payment session for a held (pending) booking, marks the
// booking pending_payment, and returns the hosted checkout URL to redirect the booker to.
func (h *Handler) startBookingCheckout(ctx context.Context, provider payments.Provider, bookingID string, priceCents int, currency, productName, slug, email string) (string, error) {
	if provider == nil || !provider.Capabilities().Webhooks {
		return "", fmt.Errorf("payments not configured")
	}
	if currency == "" {
		currency = "usd"
	}
	base := h.publicURL()
	sess, err := provider.CreateCheckout(ctx, payments.CheckoutRequest{
		AmountMinor:   int64(priceCents),
		Currency:      currency,
		ProductName:   productName,
		CustomerEmail: email,
		// Stripe substitutes {CHECKOUT_SESSION_ID}; the page shows a "payment received" banner.
		SuccessURL: base + "/book/" + slug + "?paid=1&session_id={CHECKOUT_SESSION_ID}",
		CancelURL:  base + "/book/" + slug,
		ExpiresAt:  time.Now().Add(checkoutHoldWindow),
		Metadata:   map[string]string{"booking_id": bookingID},
	})
	if err != nil {
		return "", err
	}
	if _, err := h.db.ExecContext(ctx,
		`UPDATE bookings SET payment_status = 'pending', payment_provider = ?, payment_session_id = ?,
		     checkout_expected_amount = ?, checkout_expected_currency = ?
		 WHERE id = ?`,
		provider.Name(), sess.ID, priceCents, currency, bookingID); err != nil {
		return "", err
	}
	return sess.URL, nil
}

// StripeWebhook handles POST /v1/stripe/webhook — Stripe's payment notifications. Public, but
// authenticated by the signing secret (no session cookie, so CSRF middleware doesn't apply).
func (h *Handler) StripeWebhook(w http.ResponseWriter, r *http.Request) {
	provider := h.getPaymentProvider()
	if provider == nil || !provider.Capabilities().Webhooks {
		h.writeError(w, http.StatusServiceUnavailable, "payments not configured")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "could not read body")
		return
	}
	ev, err := provider.ParseWebhook(body, r.Header, time.Now())
	if err != nil {
		// Bad signature → 400 so Stripe surfaces the failure (and a forged call is rejected).
		h.logger.WarnContext(r.Context(), "stripe webhook: verify failed", "error", err)
		h.writeError(w, http.StatusBadRequest, "signature verification failed")
		return
	}

	switch ev.Kind {
	case payments.EventCheckoutCompleted:
		if ev.Session != nil && ev.Session.Paid {
			if id := ev.Session.Metadata["booking_id"]; id != "" {
				h.confirmPaidBooking(context.Background(), id, ev.Session.ID, ev.Session.PaymentRef, ev.Session.AmountMinor, ev.Session.Currency)
			}
		}
	case payments.EventCheckoutExpired:
		if ev.Session != nil {
			if id := ev.Session.Metadata["booking_id"]; id != "" {
				h.releaseUnpaidHold(context.Background(), id)
			}
		}
	}
	// Acknowledge so Stripe stops retrying (we've durably acted, or chosen to ignore).
	w.WriteHeader(http.StatusOK)
}

// confirmPaidBooking flips a held booking to paid, records the charged amount, and fires the
// deferred confirmation side-effects. Idempotent: the conditional UPDATE (payment_status=
// 'pending') ensures only the first delivery of a (possibly retried) webhook dispatches.
func (h *Handler) confirmPaidBooking(ctx context.Context, bookingID, sessionID, paymentIntentID string, amountCents int64, currency string) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Only legacy rows with a NULL snapshot use the current event price. A checkout's
	// agreed price must survive subsequent event-type edits.
	const markPaid = `UPDATE bookings SET payment_status = 'paid', payment_ref = ?,
		     amount_paid_cents = ?, amount_paid_currency = ?
		 WHERE id = ? AND payment_status = 'pending'
		   AND payment_session_id = ? AND ? != ''
		   AND EXISTS (SELECT 1 FROM event_types et WHERE et.id = bookings.event_type_id
		       AND COALESCE(bookings.checkout_expected_amount, et.price_cents) > 0
		       AND COALESCE(bookings.checkout_expected_amount, et.price_cents) = ?
		       AND LOWER(COALESCE(bookings.checkout_expected_currency, NULLIF(et.currency, ''), 'usd')) = LOWER(?))`
	args := []any{paymentIntentID, amountCents, currency, bookingID, sessionID, sessionID, amountCents, currency}
	res, err := h.db.ExecContext(ctx, markPaid+` AND status != 'cancelled'`, args...)
	if err != nil {
		h.logger.ErrorContext(ctx, "stripe: mark booking paid", "error", err, "booking_id", bookingID)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Cancellation can win before the payment notification. Record the charge,
		// but never reconstruct or dispatch a confirmation for a cancelled booking.
		late, err := h.db.ExecContext(ctx, markPaid+` AND status = 'cancelled'`, args...)
		if err != nil {
			h.logger.ErrorContext(ctx, "stripe: record late cancelled payment", "error", err, "booking_id", bookingID)
			return
		}
		if n, _ := late.RowsAffected(); n > 0 {
			h.logger.WarnContext(ctx, "stripe: payment arrived after cancellation; refund required", "booking_id", bookingID)
			h.refundBookingPayment(ctx, bookingID)
		} else {
			h.logger.WarnContext(ctx, "stripe: skipped confirmation (payment mismatch or already resolved)", "booking_id", bookingID)
		}
		return // fail closed on session/amount/currency mismatch; never double-dispatch
	}

	b, err := h.bookingSvc.Get(ctx, bookingID)
	if err != nil || b == nil {
		h.logger.ErrorContext(ctx, "stripe: load paid booking", "error", err, "booking_id", bookingID)
		return
	}
	if b.Status == "cancelled" {
		h.refundBookingPayment(ctx, bookingID)
		return
	}
	// Reconstruct the confirmation context from the booking's event type + organizer.
	var in bookingConfirmationInput
	if err := h.db.QueryRowContext(ctx, `
		SELECT et.name, et.slug, COALESCE(NULLIF(b.location_type, ''), et.location_type), a.name, a.email, a.iana_timezone, a.locale
		FROM bookings b
		JOIN event_types et ON et.id = b.event_type_id
		JOIN booking_attendees a ON a.booking_id = b.id AND a.is_organizer = 1
		WHERE b.id = ?`, bookingID).
		Scan(&in.EventTypeName, &in.EventTypeSlug, &in.LocationType, &in.OrganizerName, &in.OrganizerEmail, &in.OrganizerTimezone, &in.OrganizerLocale); err != nil {
		h.logger.ErrorContext(ctx, "stripe: load confirmation input", "error", err, "booking_id", bookingID)
		return
	}
	// Run the same side-effects a free booking gets (calendar, emails, Zoom/Meet, webhooks) in
	// the background, so the webhook is acknowledged immediately (well under Stripe's timeout).
	// dispatchBookingConfirmation manages its own context, so fire-and-forget is safe.
	go h.dispatchBookingConfirmation(b, in) // #nosec G118 -- deliberately its own context.Background(); see dispatchBookingConfirmation's doc comment
}

// verifyPaidReturn treats the session id as a bearer capability, scoped to this
// event type. URL parameters alone never authorize a conversion or confirmation.
func (h *Handler) verifyPaidReturn(ctx context.Context, slug, sessionID string) (bool, int64, string) {
	if sessionID == "" {
		return false, 0, ""
	}
	var bookingID, paymentStatus, status string
	var amount int64
	var currency string
	if err := h.db.QueryRowContext(ctx, `SELECT b.id, b.payment_status, b.status,
		COALESCE(b.amount_paid_cents, 0), COALESCE(b.amount_paid_currency, '')
		FROM bookings b JOIN event_types et ON et.id = b.event_type_id
		WHERE b.payment_session_id = ? AND et.slug = ?`, sessionID, slug).
		Scan(&bookingID, &paymentStatus, &status, &amount, &currency); err != nil {
		return false, 0, ""
	}
	if paymentStatus == "pending" {
		provider := h.getPaymentProvider()
		if provider == nil {
			return false, 0, ""
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		session, err := provider.GetSession(ctx, sessionID)
		if err != nil || session == nil || !session.Paid || session.ID != sessionID || session.Metadata["booking_id"] != bookingID {
			return false, 0, ""
		}
		h.confirmPaidBooking(ctx, bookingID, session.ID, session.PaymentRef, session.AmountMinor, session.Currency)
		if err := h.db.QueryRowContext(ctx, `SELECT payment_status, status,
			COALESCE(amount_paid_cents, 0), COALESCE(amount_paid_currency, '') FROM bookings WHERE id = ?`, bookingID).
			Scan(&paymentStatus, &status, &amount, &currency); err != nil {
			return false, 0, ""
		}
	}
	return paymentStatus == "paid" && status != "cancelled", amount, currency
}

// releaseUnpaidHold cancels a still-pending booking whose Checkout session expired, freeing
// the slot. No-op if the booking already paid or was otherwise resolved.
func (h *Handler) releaseUnpaidHold(ctx context.Context, bookingID string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := h.db.ExecContext(ctx,
		`UPDATE bookings SET status = 'cancelled', cancellation_reason = 'payment not completed'
		 WHERE id = ? AND status = 'confirmed' AND payment_status = 'pending'`, bookingID)
	if err != nil {
		h.logger.ErrorContext(ctx, "stripe: release unpaid hold", "error", err, "booking_id", bookingID)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		h.logger.InfoContext(ctx, "stripe: released unpaid hold", "booking_id", bookingID)
	}
}

// refundBookingPayment issues a Stripe refund when a PAID booking is cancelled.
// Two concurrent cancels must not double-refund, and a Stripe failure must not
// silently keep the money: the row is claimed first with a conditional UPDATE
// (only one claimant wins), the Stripe call carries an idempotency key so a
// retried request returns the original refund, and a failed Stripe call reverts
// the claim so a later cancel retries instead of losing the refund.
func (h *Handler) refundBookingPayment(ctx context.Context, bookingID string) {
	provider := h.getPaymentProvider()
	if provider == nil || !provider.Capabilities().Refunds {
		return
	}
	var paymentRef, endAt string
	if err := h.db.QueryRowContext(ctx,
		`SELECT COALESCE(payment_ref, ''), end_at FROM bookings WHERE id = ?`,
		bookingID).Scan(&paymentRef, &endAt); err != nil {
		return
	}
	end, err := time.Parse(time.RFC3339Nano, endAt)
	if err != nil || !end.After(time.Now().UTC()) {
		h.logger.WarnContext(ctx, "stripe: refund skipped for ended booking or invalid end time", "booking_id", bookingID, "error", err)
		return
	}
	if paymentRef == "" {
		return
	}
	// Claim the refund: only a row still marked paid flips to refunding. A
	// concurrent cancel hitting the same row updates zero rows and stops.
	claimed, err := h.db.ExecContext(ctx,
		`UPDATE bookings SET payment_status = 'refunding'
		 WHERE id = ? AND payment_status = 'paid'`, bookingID)
	if err != nil {
		h.logger.ErrorContext(ctx, "stripe: claim refund", "error", err, "booking_id", bookingID)
		return
	}
	if n, _ := claimed.RowsAffected(); n == 0 {
		return // already refunded/refunding, or never paid
	}
	if err := provider.Refund(ctx, payments.RefundRequest{PaymentRef: paymentRef, IdempotencyKey: "refund:" + bookingID}); err != nil {
		h.logger.ErrorContext(ctx, "stripe: refund on cancel", "error", err, "booking_id", bookingID)
		// Revert the claim so a later cancel retries; the money was not moved.
		// If the revert itself fails, the row stays 'refunding' — still safe:
		// no other cancel will claim it, and the error is logged above.
		_, _ = h.db.ExecContext(ctx,
			`UPDATE bookings SET payment_status = 'paid'
			 WHERE id = ? AND payment_status = 'refunding'`, bookingID)
		return
	}
	if _, err := h.db.ExecContext(ctx,
		`UPDATE bookings SET payment_status = 'refunded'
		 WHERE id = ? AND payment_status = 'refunding'`, bookingID); err != nil {
		h.logger.ErrorContext(ctx, "stripe: mark refunded", "error", err, "booking_id", bookingID)
	}
}
