package booking_test

import (
	"context"
	"errors"
	"testing"

	"github.com/calnode/calnode/internal/booking"
)

// pendingParams returns CreateParams for an approval-gated booking (migration
// 00074): ApprovalPending mirrors what the handler sets when the event type
// has requires_confirmation=1.
func pendingParams(etID, hostID string) booking.CreateParams {
	return booking.CreateParams{
		EventTypeID:     etID,
		HostIDs:         []string{hostID},
		StartAt:         slot(9, 0),
		EndAt:           slot(9, 30),
		Organizer:       booking.Attendee{Name: "Alice", Email: "alice@example.com"},
		ApprovalPending: true,
	}
}

func TestCreate_pendingApprovalState(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if b.ApprovalState != booking.ApprovalPending {
		t.Errorf("ApprovalState = %q; want %q", b.ApprovalState, booking.ApprovalPending)
	}
	if b.Status != "confirmed" {
		t.Errorf("Status = %q; want confirmed (the row is real, only approval is pending)", b.Status)
	}
}

func TestCreate_pendingBlocksSlot_whenBlocksSlotOn(t *testing.T) {
	// seedEventType relies on the column default pending_blocks_slot=1.
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	if _, err := svc.Create(context.Background(), pendingParams(etID, hostID)); err != nil {
		t.Fatalf("pending Create: %v", err)
	}
	_, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(9, 0),
		EndAt:       slot(9, 30),
		Organizer:   booking.Attendee{Name: "Bob", Email: "bob@example.com"},
	})
	if err != booking.ErrDoubleBooked {
		t.Errorf("Create over blocking pending request: got %v; want ErrDoubleBooked", err)
	}
}

func TestCreate_pendingDoesNotBlock_whenBlocksSlotOff(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)
	if _, err := database.ExecContext(context.Background(),
		`UPDATE event_types SET pending_blocks_slot = 0 WHERE id = ?`, etID); err != nil {
		t.Fatalf("set pending_blocks_slot: %v", err)
	}

	if _, err := svc.Create(context.Background(), pendingParams(etID, hostID)); err != nil {
		t.Fatalf("pending Create: %v", err)
	}
	// Overlapping but different start: pending_blocks_slot=0 leaves the window
	// open. (The exact same start stays deduped by idx_bookings_no_double —
	// pending requests keep exact-time uniqueness regardless of the flag, so two
	// requests can never both be approved into the same slot.)
	if _, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(9, 15),
		EndAt:       slot(9, 45),
		Organizer:   booking.Attendee{Name: "Bob", Email: "bob@example.com"},
	}); err != nil {
		t.Errorf("Create over non-blocking pending request: got %v; want nil", err)
	}
}

func TestSetApproval_approveThenDoubleBooked(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalApproved); err != nil {
		t.Fatalf("SetApproval approve: %v", err)
	}
	got, err := svc.Get(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ApprovalState != booking.ApprovalApproved {
		t.Errorf("ApprovalState = %q; want %q", got.ApprovalState, booking.ApprovalApproved)
	}
	// An approved booking keeps holding the slot.
	if _, err := svc.Create(context.Background(), pendingParams(etID, hostID)); err != booking.ErrDoubleBooked {
		t.Errorf("Create over approved booking: got %v; want ErrDoubleBooked", err)
	}
}

func TestSetApproval_declineReleasesSlot(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalDeclined); err != nil {
		t.Fatalf("SetApproval decline: %v", err)
	}
	if _, err := svc.Create(context.Background(), pendingParams(etID, hostID)); err != nil {
		t.Errorf("Create over declined request: got %v; want nil (slot released)", err)
	}
}

func TestSetApproval_expireReleasesSlot(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// The worker expires unscoped ("" hostID).
	if err := svc.SetApproval(context.Background(), "", b.ID, booking.ApprovalExpired); err != nil {
		t.Fatalf("SetApproval expire: %v", err)
	}
	if _, err := svc.Create(context.Background(), pendingParams(etID, hostID)); err != nil {
		t.Errorf("Create over expired request: got %v; want nil (slot released)", err)
	}
}

func TestSetApproval_secondDecisionRejected(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalApproved); err != nil {
		t.Fatalf("first SetApproval: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalDeclined); !errors.Is(err, booking.ErrNotPending) {
		t.Errorf("second SetApproval: got %v; want ErrNotPending", err)
	}
}

func TestSetApproval_RejectsConflict(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)
	// pending_blocks_slot=0: the request doesn't hold the slot, so a confirmed
	// booking can overlap it while it waits for a decision.
	if _, err := database.ExecContext(context.Background(),
		`UPDATE event_types SET pending_blocks_slot = 0 WHERE id = ?`, etID); err != nil {
		t.Fatalf("set pending_blocks_slot: %v", err)
	}

	p, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("pending Create: %v", err)
	}
	if _, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(9, 15),
		EndAt:       slot(9, 45),
		Organizer:   booking.Attendee{Name: "Bob", Email: "bob@example.com"},
	}); err != nil {
		t.Fatalf("overlapping Create: %v", err)
	}
	// Approving now would make the pending request an active conflicting booking.
	if err := svc.SetApproval(context.Background(), hostID, p.ID, booking.ApprovalApproved); !errors.Is(err, booking.ErrDoubleBooked) {
		t.Errorf("approve over conflict: got %v; want ErrDoubleBooked", err)
	}
	// Declining is still allowed — it releases rather than activates.
	if err := svc.SetApproval(context.Background(), hostID, p.ID, booking.ApprovalDeclined); err != nil {
		t.Errorf("decline after conflict: got %v; want nil", err)
	}
}

func TestSetApproval_RejectsCancelled(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Cancel leaves approval_state='pending' — the request must stay decided.
	if err := svc.Cancel(context.Background(), hostID, b.ID, "x"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalApproved); !errors.Is(err, booking.ErrAlreadyCancelled) {
		t.Errorf("approve cancelled booking: got %v; want ErrAlreadyCancelled", err)
	}
}

func TestSetApproval_wrongHost(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	otherHost := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), pendingParams(etID, hostID))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetApproval(context.Background(), otherHost, b.ID, booking.ApprovalApproved); !errors.Is(err, booking.ErrNotFound) {
		t.Errorf("SetApproval by non-host: got %v; want ErrNotFound", err)
	}
}

func TestSetApproval_notPending(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	// A booking whose event type never asked for confirmation stays 'none'.
	b, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(9, 0),
		EndAt:       slot(9, 30),
		Organizer:   booking.Attendee{Name: "Alice", Email: "alice@example.com"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetApproval(context.Background(), hostID, b.ID, booking.ApprovalApproved); !errors.Is(err, booking.ErrNotPending) {
		t.Errorf("SetApproval on non-pending booking: got %v; want ErrNotPending", err)
	}
}
