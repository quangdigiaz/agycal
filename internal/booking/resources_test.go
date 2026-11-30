package booking_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/uid"
)

// seedResource inserts a shared resource (migration 00076) owned by userID and
// returns its id.
func seedResource(t *testing.T, database *sql.DB, userID string, capacity int) string {
	t.Helper()
	id := uid.New()
	_, err := database.ExecContext(context.Background(), `
		INSERT INTO resources (id, user_id, name, capacity, created_at)
		VALUES (?, ?, 'Room', ?, '2026-06-01T00:00:00Z')`, id, userID, capacity)
	if err != nil {
		t.Fatalf("seed resource: %v", err)
	}
	return id
}

// linkResource attaches resID to the event type's pool.
func linkResource(t *testing.T, database *sql.DB, etID, resID string) {
	t.Helper()
	if _, err := database.ExecContext(context.Background(), `
		INSERT INTO event_type_resources (event_type_id, resource_id) VALUES (?, ?)`,
		etID, resID); err != nil {
		t.Fatalf("link resource: %v", err)
	}
}

// claimedResource returns the resource id the booking was assigned, or "".
func claimedResource(t *testing.T, database *sql.DB, bookingID string) string {
	t.Helper()
	var resID string
	err := database.QueryRowContext(context.Background(),
		`SELECT resource_id FROM booking_resources WHERE booking_id = ?`, bookingID).Scan(&resID)
	if err == sql.ErrNoRows {
		return ""
	}
	if err != nil {
		t.Fatalf("claimed resource: %v", err)
	}
	return resID
}

func resourceParams(etID, hostID string, h, m int) booking.CreateParams {
	return booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(h, m),
		EndAt:       slot(h, m+30),
		Organizer:   booking.Attendee{Name: "A", Email: "a" + hostID + "@example.com"},
	}
}

func TestCreate_claimsResource(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)
	resID := seedResource(t, database, hostID, 1)
	linkResource(t, database, etID, resID)

	b, err := svc.Create(context.Background(), resourceParams(etID, hostID, 9, 0))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := claimedResource(t, database, b.ID); got != resID {
		t.Errorf("claimed resource = %q; want %q", got, resID)
	}
}

func TestCreate_exhaustedPoolFailsEvenWithFreeHost(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	h2 := seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 1))

	if _, err := svc.Create(context.Background(), resourceParams(etID, h1, 9, 0)); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	// h2 is free, but the only room is taken — resource exhaustion must fail the
	// create inside the same transaction.
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != booking.ErrDoubleBooked {
		t.Errorf("Create with exhausted pool: got %v; want ErrDoubleBooked", err)
	}
}

func TestCreate_capacityTwoAllowsTwoBookings(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2, h3 := seedHost(t, database), seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 2))

	if _, err := svc.Create(context.Background(), resourceParams(etID, h1, 9, 0)); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != nil {
		t.Fatalf("second (within capacity): %v", err)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h3, 9, 0)); err != booking.ErrDoubleBooked {
		t.Errorf("third (over capacity): got %v; want ErrDoubleBooked", err)
	}
}

func TestCreate_poolTakesFirstFreeResource(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2, h3 := seedHost(t, database), seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	r1 := seedResource(t, database, h1, 1)
	r2 := seedResource(t, database, h1, 1)
	linkResource(t, database, etID, r1)
	linkResource(t, database, etID, r2)

	b1, err := svc.Create(context.Background(), resourceParams(etID, h1, 9, 0))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	b2, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0))
	if err != nil {
		t.Fatalf("second (other resource): %v", err)
	}
	got1, got2 := claimedResource(t, database, b1.ID), claimedResource(t, database, b2.ID)
	if got1 == "" || got2 == "" || got1 == got2 {
		t.Errorf("claims = %q, %q; want two different resources", got1, got2)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h3, 9, 0)); err != booking.ErrDoubleBooked {
		t.Errorf("third (pool of 2 exhausted): got %v; want ErrDoubleBooked", err)
	}
}

func TestCreate_cancelReleasesResource(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 1))

	b, err := svc.Create(context.Background(), resourceParams(etID, h1, 9, 0))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Cancel(context.Background(), h1, b.ID, "test"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != nil {
		t.Errorf("Create after cancel: got %v; want nil (resource released)", err)
	}
}

func TestCreate_declinedPendingReleasesResource(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 1))

	p := resourceParams(etID, h1, 9, 0)
	p.ApprovalPending = true
	b, err := svc.Create(context.Background(), p)
	if err != nil {
		t.Fatalf("pending Create: %v", err)
	}
	// While pending (blocks by default), the pool is exhausted for h2.
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != booking.ErrDoubleBooked {
		t.Fatalf("Create over blocking pending: got %v; want ErrDoubleBooked", err)
	}
	if err := svc.SetApproval(context.Background(), h1, b.ID, booking.ApprovalDeclined); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != nil {
		t.Errorf("Create after decline: got %v; want nil (resource released)", err)
	}
}

func TestReschedule_RejectsExhaustedResource(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 1))

	// B (h1) holds the only room at 10:00; A (h2) holds it at 09:00.
	if _, err := svc.Create(context.Background(), resourceParams(etID, h1, 10, 0)); err != nil {
		t.Fatalf("B create: %v", err)
	}
	a, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0))
	if err != nil {
		t.Fatalf("A create: %v", err)
	}
	// Moving A to 10:00 leaves h2 free but exhausts the cap-1 pool.
	if _, err := svc.Reschedule(context.Background(), a.ID, slot(10, 0), slot(10, 30)); err != booking.ErrDoubleBooked {
		t.Errorf("Reschedule into exhausted pool: got %v; want ErrDoubleBooked", err)
	}
	// A valid move keeps working and keeps a claim row.
	if _, err := svc.Reschedule(context.Background(), a.ID, slot(11, 0), slot(11, 30)); err != nil {
		t.Fatalf("Reschedule to free time: %v", err)
	}
	if got := claimedResource(t, database, a.ID); got == "" {
		t.Error("booking lost its resource claim after reschedule")
	}
}

func TestCreate_pendingNonBlockingKeepsResourceFree(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	h1, h2 := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, h1)
	linkResource(t, database, etID, seedResource(t, database, h1, 1))
	if _, err := database.ExecContext(context.Background(),
		`UPDATE event_types SET pending_blocks_slot = 0 WHERE id = ?`, etID); err != nil {
		t.Fatalf("set pending_blocks_slot: %v", err)
	}

	p := resourceParams(etID, h1, 9, 0)
	p.ApprovalPending = true
	if _, err := svc.Create(context.Background(), p); err != nil {
		t.Fatalf("pending Create: %v", err)
	}
	if _, err := svc.Create(context.Background(), resourceParams(etID, h2, 9, 0)); err != nil {
		t.Errorf("Create over non-blocking pending: got %v; want nil", err)
	}
}
