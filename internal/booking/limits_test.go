package booking_test

import (
	"context"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
)

// limitParams builds params for a booking on 2026-06-15 (a Monday) at h:m with
// the given frequency limits.
func limitParams(etID, hostID string, h, m int, l booking.FrequencyLimits) booking.CreateParams {
	return booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(h, m),
		EndAt:       slot(h, m+30),
		Organizer:   booking.Attendee{Name: "A", Email: "a" + hostID + "@example.com"},
		Limits:      l,
	}
}

// at returns the params' start moved to a specific UTC date.
func at(p booking.CreateParams, y time.Month, d, h, m int) booking.CreateParams {
	p.StartAt = time.Date(slot(0, 0).Year(), y, d, h, m, 0, 0, time.UTC)
	p.EndAt = p.StartAt.Add(30 * time.Minute)
	return p
}

func TestCreate_dailyCapBlocksSecondSameDay(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1}

	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 9, 0, l)); err != nil {
		t.Fatalf("first: %v", err)
	}
	// A different host later the same UTC day is still the same window.
	if _, err := svc.Create(context.Background(), limitParams(etID, h2, 14, 0, l)); err != booking.ErrFrequencyLimitReached {
		t.Errorf("same-day over cap: got %v; want ErrFrequencyLimitReached", err)
	}
	// The next UTC day is a fresh window.
	p := at(limitParams(etID, h2, 9, 0, l), time.June, 16, 9, 0)
	if _, err := svc.Create(context.Background(), p); err != nil {
		t.Errorf("next-day: got %v; want nil", err)
	}
}

func TestCreate_weeklyCapSpansTwoDays(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerWeek: 1}

	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 9, 0, l)); err != nil {
		t.Fatalf("Mon: %v", err)
	}
	// Friday of the same ISO week is still inside the window.
	p := at(limitParams(etID, h1, 9, 0, l), time.June, 19, 10, 0)
	if _, err := svc.Create(context.Background(), p); err != booking.ErrFrequencyLimitReached {
		t.Errorf("same-week: got %v; want ErrFrequencyLimitReached", err)
	}
	// Next Monday opens a new ISO week.
	p = at(limitParams(etID, h1, 9, 0, l), time.June, 22, 10, 0)
	if _, err := svc.Create(context.Background(), p); err != nil {
		t.Errorf("next-week: got %v; want nil", err)
	}
}

func TestCreate_monthlyAndYearlyCaps(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	etID := seedEventType(t, database, h1)

	l := booking.FrequencyLimits{PerMonth: 1}
	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 9, 0, l)); err != nil {
		t.Fatalf("June 15: %v", err)
	}
	p := at(limitParams(etID, h1, 9, 0, l), time.June, 30, 9, 0)
	if _, err := svc.Create(context.Background(), p); err != booking.ErrFrequencyLimitReached {
		t.Errorf("same-month: got %v; want ErrFrequencyLimitReached", err)
	}
	p = at(limitParams(etID, h1, 9, 0, l), time.July, 1, 9, 0)
	if _, err := svc.Create(context.Background(), p); err != nil {
		t.Errorf("next-month: got %v; want nil", err)
	}

	// Yearly cap of 1: June and July bookings already exhaust 2026.
	lYear := booking.FrequencyLimits{PerYear: 1}
	p = at(limitParams(etID, h1, 9, 0, lYear), time.August, 3, 9, 0)
	if _, err := svc.Create(context.Background(), p); err != booking.ErrFrequencyLimitReached {
		t.Errorf("same-year over cap: got %v; want ErrFrequencyLimitReached", err)
	}
}

func TestCreate_cancelAndDeclineReleaseQuota(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1}

	b, err := svc.Create(context.Background(), limitParams(etID, h1, 9, 0, l))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := svc.Cancel(context.Background(), h1, b.ID, "x"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Cancelled bookings free the window.
	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 10, 0, l)); err != nil {
		t.Errorf("after cancel: got %v; want nil", err)
	}
}

func TestCreate_pendingCountsOnlyWhenBlocking(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1}

	// pending_blocks_slot defaults on: a pending request consumes the cap.
	p := limitParams(etID, h1, 9, 0, l)
	p.ApprovalPending = true
	b, err := svc.Create(context.Background(), p)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 10, 0, l)); err != booking.ErrFrequencyLimitReached {
		t.Fatalf("over blocking pending: got %v; want ErrFrequencyLimitReached", err)
	}
	// Declining releases the quota again.
	if err := svc.SetApproval(context.Background(), h1, b.ID, booking.ApprovalDeclined); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if _, err := svc.Create(context.Background(), limitParams(etID, h1, 10, 0, l)); err != nil {
		t.Errorf("after decline: got %v; want nil", err)
	}
}

func TestCreate_perMemberCapCountsAcrossEventTypes(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	et1 := seedEventType(t, database, h1)
	et2 := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1, PerMember: true}

	// One booking for h1 via et1 fills h1's personal daily quota…
	if _, err := svc.Create(context.Background(), limitParams(et1, h1, 9, 0, l)); err != nil {
		t.Fatalf("et1: %v", err)
	}
	// …so a booking on a DIFFERENT event type later that day still caps him.
	p := limitParams(et2, h1, 11, 0, l)
	if _, err := svc.Create(context.Background(), p); err != booking.ErrFrequencyLimitReached {
		t.Errorf("et2 same host same day: got %v; want ErrFrequencyLimitReached", err)
	}
}

func TestCreate_perMemberRotatesPastCappedHost(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1, PerMember: true}

	// h1 already used his personal daily quota on a different event type.
	other := seedEventType(t, database, h1)
	if _, err := svc.Create(context.Background(), limitParams(other, h1, 8, 0, l)); err != nil {
		t.Fatalf("seed h1 quota: %v", err)
	}
	// A round-robin pool [h1,h2] must skip capped h1 and land on h2.
	p := limitParams(etID, h1, 10, 0, l)
	p.RoutingMode = "round_robin"
	p.HostIDs = []string{h1, h2}
	p.RRStrategy = "priority"
	b, err := svc.Create(context.Background(), p)
	if err != nil {
		t.Fatalf("rr create: %v", err)
	}
	if b.HostID != h2 {
		t.Errorf("chosen host = %q; want uncapped %q", b.HostID, h2)
	}
}

func TestCreate_zeroLimitsNeverCap(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	etID := seedEventType(t, database, h1)
	for i := 0; i < 3; i++ {
		p := limitParams(etID, h1, 9+i, 0, booking.FrequencyLimits{})
		if _, err := svc.Create(context.Background(), p); err != nil {
			t.Fatalf("booking %d with no limits: %v", i, err)
		}
	}
}

func TestReschedule_RejectsFrequencyCap(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1}
	// Reschedule loads caps from the event type row, not CreateParams.
	if _, err := database.ExecContext(context.Background(),
		`UPDATE event_types SET limit_per_day = 1 WHERE id = ?`, etID); err != nil {
		t.Fatalf("set limit_per_day: %v", err)
	}

	// A on day1 (June 15), B on day2 (June 16) — day2's cap is already spent.
	a, err := svc.Create(context.Background(), limitParams(etID, h1, 9, 0, l))
	if err != nil {
		t.Fatalf("A create: %v", err)
	}
	if _, err := svc.Create(context.Background(), at(limitParams(etID, h2, 9, 0, l), time.June, 16, 9, 0)); err != nil {
		t.Fatalf("B create: %v", err)
	}
	// Moving A into day2 must hit the cap even though h1 is free that day.
	day2 := time.Date(slot(0, 0).Year(), time.June, 16, 10, 0, 0, 0, time.UTC)
	if _, err := svc.Reschedule(context.Background(), a.ID, day2, day2.Add(30*time.Minute)); err != booking.ErrFrequencyLimitReached {
		t.Errorf("Reschedule into capped day: got %v; want ErrFrequencyLimitReached", err)
	}
	// A same-day move only counts the booking itself (excluded) — still fine.
	if _, err := svc.Reschedule(context.Background(), a.ID, slot(10, 30), slot(11, 0)); err != nil {
		t.Errorf("same-day self-move: got %v; want nil", err)
	}
}

// memberOverLimit must not fire for a plain event-type cap even when the
// caller happens to set HostIDs — prove a second host can still book.
func TestCreate_eventTypeCapDoesNotFollowThePerson(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	et1 := seedEventType(t, database, h1)
	et2 := seedEventType(t, database, h1)
	l := booking.FrequencyLimits{PerDay: 1} // PerMember off

	if _, err := svc.Create(context.Background(), limitParams(et1, h1, 9, 0, l)); err != nil {
		t.Fatalf("et1: %v", err)
	}
	// et1's cap is exhausted, but h1 himself is not capped — et2 is a separate pool.
	if _, err := svc.Create(context.Background(), limitParams(et2, h1, 11, 0, l)); err != nil {
		t.Errorf("et2 (separate pool): got %v; want nil", err)
	}
	if _, err := svc.Create(context.Background(), limitParams(et1, h2, 14, 0, l)); err != booking.ErrFrequencyLimitReached {
		t.Errorf("et1 over cap: got %v; want ErrFrequencyLimitReached", err)
	}
}
