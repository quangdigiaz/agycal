package booking_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/booking"
)

// futureParams returns params for a booking ~48h from now — still upcoming, so
// Claim's ended-booking check doesn't fire on it.
func futureParams(etID, hostID string) booking.CreateParams {
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)
	return booking.CreateParams{
		EventTypeID: etID,
		HostIDs:     []string{hostID},
		StartAt:     start,
		EndAt:       start.Add(30 * time.Minute),
		Organizer:   booking.Attendee{Name: "A", Email: "a@example.com"},
	}
}

// watch inserts an event_type_watchers row (migration 00078).
func watch(t *testing.T, database *sql.DB, etID, userID string) {
	t.Helper()
	if _, err := database.ExecContext(context.Background(), `
		INSERT INTO event_type_watchers (event_type_id, user_id) VALUES (?, ?)`,
		etID, userID); err != nil {
		t.Fatalf("watch: %v", err)
	}
}

// hostsOf returns the user_ids currently hosting the booking.
func hostsOf(t *testing.T, database *sql.DB, bookingID string) map[string]int {
	t.Helper()
	rows, err := database.QueryContext(context.Background(),
		`SELECT user_id, is_primary FROM booking_hosts WHERE booking_id = ?`, bookingID)
	if err != nil {
		t.Fatalf("hostsOf: %v", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var u string
		var p int
		if err := rows.Scan(&u, &p); err != nil {
			t.Fatalf("hostsOf scan: %v", err)
		}
		out[u] = p
	}
	return out
}

func TestClaim_watcherTakesASeat(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host := seedHost(t, database)
	watcher := seedHost(t, database)
	etID := seedEventType(t, database, host)
	watch(t, database, etID, watcher)

	b, err := svc.Create(context.Background(), futureParams(etID, host))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Claim(context.Background(), watcher, b.ID); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	got := hostsOf(t, database, b.ID)
	p, ok := got[watcher]
	if !ok {
		t.Fatalf("watcher not in booking_hosts: %v", got)
	}
	if p != 0 {
		t.Errorf("claimed host is_primary = %d; want 0 (primary stays with %q)", p, host)
	}
	if got[host] != 1 {
		t.Errorf("original primary lost their seat: %v", got)
	}
}

func TestClaim_rejectsNonWatcher(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host, outsider := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, host)

	b, err := svc.Create(context.Background(), futureParams(etID, host))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Claim(context.Background(), outsider, b.ID); err != booking.ErrNotWatcher {
		t.Errorf("Claim by non-watcher: got %v; want ErrNotWatcher", err)
	}
	if err := svc.Claim(context.Background(), outsider, "no-such-id"); err != booking.ErrNotFound {
		t.Errorf("Claim unknown booking: got %v; want ErrNotFound", err)
	}
}

func TestClaim_rejectsExistingHostAndCancelled(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host, watcher := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, host)
	// The primary host is also a watcher — claiming their own booking is a 409.
	watch(t, database, etID, host)
	watch(t, database, etID, watcher)

	b, err := svc.Create(context.Background(), futureParams(etID, host))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Claim(context.Background(), host, b.ID); err != booking.ErrHostAlreadyAssigned {
		t.Errorf("Claim by existing host: got %v; want ErrHostAlreadyAssigned", err)
	}
	if err := svc.Cancel(context.Background(), host, b.ID, "x"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := svc.Claim(context.Background(), watcher, b.ID); err != booking.ErrAlreadyCancelled {
		t.Errorf("Claim cancelled booking: got %v; want ErrAlreadyCancelled", err)
	}
}

func TestList_watcherSeesBookingsTheyDoNotHost(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host, watcher, stranger := seedHost(t, database), seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, host)
	watch(t, database, etID, watcher)

	b, err := svc.Create(context.Background(), futureParams(etID, host))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := svc.List(context.Background(), booking.ListFilter{ViewerID: watcher})
	if err != nil {
		t.Fatalf("List for watcher: %v", err)
	}
	if len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("watcher's list = %v; want just %q", got, b.ID)
	}
	got, err = svc.List(context.Background(), booking.ListFilter{ViewerID: stranger})
	if err != nil {
		t.Fatalf("List for stranger: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("non-watcher non-host sees %d bookings; want 0", len(got))
	}
	// Once claimed, the booking is still in their list via the host seat.
	if err := svc.Claim(context.Background(), watcher, b.ID); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	got, err = svc.List(context.Background(), booking.ListFilter{ViewerID: watcher})
	if err != nil {
		t.Fatalf("List after claim: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("watcher's list after claim = %d; want 1", len(got))
	}
}

func TestLifecycleGuards(t *testing.T) {
	for _, action := range []string{"cancel", "cancelID", "cancelToken", "reschedule", "declined", "expired", "pendingClaim", "busyClaim", "watcherApproval"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			database := newTestDB(t)
			svc := booking.New(database)
			host, watcher := seedHost(t, database), seedHost(t, database)
			etID := seedEventType(t, database, host)
			watch(t, database, etID, watcher)
			p := futureParams(etID, host)
			b, err := svc.Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			setState := func(state string) {
				t.Helper()
				if _, err := database.Exec(`UPDATE bookings SET approval_state = ? WHERE id = ?`, state, b.ID); err != nil {
					t.Fatal(err)
				}
			}
			var want error
			switch action {
			case "cancel", "cancelID", "cancelToken", "reschedule":
				if _, err := database.Exec(`UPDATE bookings SET start_at = ?, end_at = ? WHERE id = ?`, time.Now().UTC().Add(-2*time.Hour).Format(time.RFC3339Nano), time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano), b.ID); err != nil {
					t.Fatal(err)
				}
				want = booking.ErrBookingEnded
				switch action {
				case "cancel":
					err = svc.Cancel(ctx, host, b.ID, "test")
				case "cancelID":
					err = svc.CancelByID(ctx, b.ID, "test")
				case "cancelToken":
					var token string
					token, err = svc.IssueManageToken(ctx, b.ID)
					if err != nil {
						t.Fatal(err)
					}
					_, err = svc.CancelByToken(ctx, token, "test")
				case "reschedule":
					_, err = svc.Reschedule(ctx, b.ID, p.StartAt.Add(time.Hour), p.EndAt.Add(time.Hour))
				}
			case "declined", "expired":
				setState(action)
				_, err = svc.Reschedule(ctx, b.ID, p.StartAt.Add(time.Hour), p.EndAt.Add(time.Hour))
				want = booking.ErrApprovalState
			case "pendingClaim":
				setState(booking.ApprovalPending)
				err = svc.Claim(ctx, watcher, b.ID)
				want = booking.ErrApprovalState
			case "busyClaim":
				otherET := seedEventType(t, database, watcher)
				if _, err := svc.Create(ctx, futureParams(otherET, watcher)); err != nil {
					t.Fatal(err)
				}
				err = svc.Claim(ctx, watcher, b.ID)
				want = booking.ErrDoubleBooked
			case "watcherApproval":
				if err := svc.Claim(ctx, watcher, b.ID); err != nil {
					t.Fatal(err)
				}
				setState(booking.ApprovalPending)
				err = svc.SetApproval(ctx, watcher, b.ID, booking.ApprovalApproved)
				want = booking.ErrNotFound
			}
			if err != want {
				t.Fatalf("got %v; want %v", err, want)
			}
		})
	}
}

func TestClaim_RejectsEndedBooking(t *testing.T) {
	database := newTestDB(t)
	svc := booking.New(database)
	host, watcher := seedHost(t, database), seedHost(t, database)
	etID := seedEventType(t, database, host)
	watch(t, database, etID, watcher)

	p := futureParams(etID, host)
	p.StartAt = time.Now().UTC().Add(-2 * time.Hour)
	p.EndAt = p.StartAt.Add(30 * time.Minute)
	b, err := svc.Create(context.Background(), p)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.Claim(context.Background(), watcher, b.ID); err != booking.ErrBookingEnded {
		t.Errorf("Claim on ended booking: got %v; want ErrBookingEnded", err)
	}
}
