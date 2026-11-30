package booking_test

import (
	"context"
	"testing"

	"github.com/calnode/calnode/internal/booking"
)

// Migration 00080: a guest_note written at create time is stored and returned,
// and host_note is host-scoped — only a booking_hosts member may write it.
func TestCreate_storesGuestNote(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

	b, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     slot(9, 0),
		EndAt:       slot(9, 30),
		Organizer:   booking.Attendee{Name: "Alice", Email: "alice@example.com"},
		GuestNote:   "Vegetarian lunch, please",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := svc.Get(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.GuestNote != "Vegetarian lunch, please" {
		t.Errorf("GuestNote = %q; want %q", got.GuestNote, "Vegetarian lunch, please")
	}
	if got.HostNote != "" {
		t.Errorf("HostNote = %q; want empty at creation", got.HostNote)
	}
}

func TestSetHostNote_hostWritesAndReadsBack(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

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
	if err := svc.SetHostNote(context.Background(), hostID, b.ID, "VIP — prep paperwork"); err != nil {
		t.Fatalf("SetHostNote: %v", err)
	}
	got, err := svc.Get(context.Background(), b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.HostNote != "VIP — prep paperwork" {
		t.Errorf("HostNote = %q; want %q", got.HostNote, "VIP — prep paperwork")
	}
}

func TestSetHostNote_rejectsNonHost(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	hostID := seedHost(t, database)
	other := seedHost(t, database)
	etID := seedEventType(t, database, hostID)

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
	if err := svc.SetHostNote(context.Background(), other, b.ID, "not my booking"); err != booking.ErrNotFound {
		t.Errorf("SetHostNote by non-host: got %v; want ErrNotFound", err)
	}
	if err := svc.SetHostNote(context.Background(), hostID, "nonexistent", "ghost"); err != booking.ErrNotFound {
		t.Errorf("SetHostNote on missing booking: got %v; want ErrNotFound", err)
	}
}

func TestSetHostNote_nonPrimaryHostMayWrite(t *testing.T) {
	// A Group/RR secondary host attends the booking too — they should be able to
	// write the private note, not only the primary.
	database := newTestDB(t)
	svc := booking.New(database)
	h1 := seedHost(t, database)
	h2 := seedHost(t, database)
	etID := seedEventType(t, database, h1)

	b, err := svc.Create(context.Background(), booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{h1, h2},
		RoutingMode: "collective",
		StartAt:     slot(9, 0), EndAt: slot(9, 30),
		Organizer: booking.Attendee{Name: "Alice", Email: "alice@example.com"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetHostNote(context.Background(), h2, b.ID, "h2 note"); err != nil {
		t.Errorf("SetHostNote by non-primary host: %v", err)
	}
}
