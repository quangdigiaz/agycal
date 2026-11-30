package booking

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/calnode/calnode/internal/db"
	"github.com/calnode/calnode/internal/uid"
)

// Service handles booking creation and lifecycle.
type Service struct {
	db *sql.DB
}

// New returns a Service backed by db.
func New(db *sql.DB) *Service {
	return &Service{db: db}
}

// Create inserts a new confirmed booking inside a transaction.
// It checks for overlapping bookings for every host in p.HostIDs before
// inserting, satisfying the double-booking guard described in §6.4.
// The partial unique index on (host_id, start_at) acts as a secondary guard
// for exact-start-time collisions; both paths return ErrDoubleBooked.
func (s *Service) Create(ctx context.Context, p CreateParams) (*Booking, error) {
	if len(p.HostIDs) == 0 {
		return nil, fmt.Errorf("booking: HostIDs must not be empty")
	}

	startStr := p.StartAt.UTC().Format(time.RFC3339Nano)
	endStr := p.EndAt.UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("booking: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	now := time.Now().UTC().Format(time.RFC3339Nano)

	// Select hosts. Round-robin picks one *free* candidate from the rotation pool
	// per p.RRStrategy (free candidates stay in priority order). Any
	// other mode requires every HostID free and all of them attend (Normal = one
	// host; Group/collective = several). Optional hosts join only if free.
	// `assigned` is everyone who will attend; `chosenHost` is the primary.
	var chosenHost string
	var assigned []string
	if p.RoutingMode == "round_robin" {
		// Fixed hosts always attend — all must be free and under any per-member cap.
		for _, hostID := range p.RequiredHosts {
			busy, err := hostBusy(ctx, tx, hostID, startStr, endStr, "")
			if err != nil {
				return nil, fmt.Errorf("booking: overlap check: %w", err)
			}
			if busy {
				return nil, ErrDoubleBooked
			}
			if capped, err := s.memberOverLimit(ctx, tx, hostID, p.Limits, p.StartAt, ""); err != nil {
				return nil, fmt.Errorf("booking: member limit check: %w", err)
			} else if capped {
				return nil, ErrFrequencyLimitReached
			}
			assigned = append(assigned, hostID)
		}
		// Rotation pool — pick exactly one free host by strategy.
		var free []string
		for _, hostID := range p.HostIDs {
			busy, err := hostBusy(ctx, tx, hostID, startStr, endStr, "")
			if err != nil {
				return nil, fmt.Errorf("booking: overlap check: %w", err)
			}
			if !busy {
				free = append(free, hostID)
			}
		}
		if len(free) == 0 {
			return nil, ErrDoubleBooked
		}
		// Per-member caps rotate too: a capped member is skipped like a busy one.
		if p.Limits.PerMember && p.Limits.Any() {
			var uncapped []string
			for _, hostID := range free {
				capped, err := s.memberOverLimit(ctx, tx, hostID, p.Limits, p.StartAt, "")
				if err != nil {
					return nil, fmt.Errorf("booking: member limit check: %w", err)
				}
				if !capped {
					uncapped = append(uncapped, hostID)
				}
			}
			if len(uncapped) == 0 {
				return nil, ErrFrequencyLimitReached
			}
			free = uncapped
		}
		chosen, err := pickRotationHost(ctx, tx, p.EventTypeID, p.RRStrategy, free, now)
		if err != nil {
			return nil, err
		}
		chosenHost = chosen
		assigned = append(assigned, chosen)
	} else {
		for _, hostID := range p.HostIDs {
			busy, err := hostBusy(ctx, tx, hostID, startStr, endStr, "")
			if err != nil {
				return nil, fmt.Errorf("booking: overlap check: %w", err)
			}
			if busy {
				return nil, ErrDoubleBooked
			}
			if capped, err := s.memberOverLimit(ctx, tx, hostID, p.Limits, p.StartAt, ""); err != nil {
				return nil, fmt.Errorf("booking: member limit check: %w", err)
			} else if capped {
				return nil, ErrFrequencyLimitReached
			}
		}
		chosenHost = p.HostIDs[0]
		assigned = append(assigned, p.HostIDs...)
	}

	// Optional hosts attend only if free; a busy one is simply left off.
	for _, hostID := range p.OptionalHosts {
		if slices.Contains(assigned, hostID) {
			continue
		}
		busy, err := hostBusy(ctx, tx, hostID, startStr, endStr, "")
		if err != nil {
			return nil, fmt.Errorf("booking: optional overlap check: %w", err)
		}
		if !busy {
			assigned = append(assigned, hostID)
		}
	}

	// Enforce the per-invitee active-booking cap (0 = unlimited). "Active" means a
	// non-cancelled booking for this event type, held by the same email, that has
	// not yet ended — past bookings don't count. Checked inside the transaction so
	// two simultaneous submissions by the same invitee can't both slip past.
	if p.MaxActivePerInvitee > 0 {
		var active int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM bookings b
			JOIN booking_attendees a ON a.booking_id = b.id AND a.is_organizer = 1
			WHERE b.event_type_id = ? AND b.status != 'cancelled'
			  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
			  AND b.end_at > ? AND a.email = ? COLLATE NOCASE`,
			p.EventTypeID, now, p.Organizer.Email).Scan(&active); err != nil {
			return nil, fmt.Errorf("booking: active-limit check: %w", err)
		}
		if active >= p.MaxActivePerInvitee {
			return nil, ErrBookingLimitReached
		}
	}

	// Event-type frequency caps (migration 00077): count bookings that START in
	// the same UTC window (day / ISO week / month / year) as this request.
	// Per-member caps were already applied during host selection above — here
	// we only count the event type as a whole. Same active predicate as
	// MaxActivePerInvitee: cancelled/declined/expired bookings release quota.
	if !p.Limits.PerMember {
		over, err := frequencyOverLimit(ctx, tx, p.EventTypeID, p.Limits, p.StartAt, "")
		if err != nil {
			return nil, err
		}
		if over {
			return nil, ErrFrequencyLimitReached
		}
	}

	// Hourly per-email throttle, inside the transaction for the same reason:
	// two simultaneous submissions must not both read below the cap and both
	// insert. Counts cancelled bookings too, bounding book/cancel/rebook churn.
	if p.MaxBookingsPerHour > 0 {
		var recent int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM bookings b
			JOIN booking_attendees a ON a.booking_id = b.id AND a.is_organizer = 1
			WHERE a.email = ? COLLATE NOCASE AND b.created_at > ?`,
			p.Organizer.Email, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)).Scan(&recent); err != nil {
			return nil, fmt.Errorf("booking: hourly throttle check: %w", err)
		}
		if recent >= p.MaxBookingsPerHour {
			return nil, ErrEmailThrottled
		}
	}

	bookingID := uid.New()
	inviteDelivery := p.InviteDelivery
	if inviteDelivery == "" {
		inviteDelivery = InviteByCalendar
	}

	approvalState := ApprovalNone
	if p.ApprovalPending {
		approvalState = ApprovalPending
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO bookings
		  (id, event_type_id, host_id, start_at, end_at, status, location_value, location_type,
		   invite_delivery, approval_state, guest_note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'confirmed', ?, ?, ?, ?, ?, ?, ?)`,
		bookingID, p.EventTypeID, chosenHost, startStr, endStr, p.LocationValue, p.LocationType,
		inviteDelivery, approvalState, p.GuestNote, now, now)
	if err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrDoubleBooked
		}
		return nil, fmt.Errorf("booking: insert: %w", err)
	}

	// Record every attending host; the primary mirrors bookings.host_id.
	for _, hostID := range assigned {
		isPrimary := 0
		if hostID == chosenHost {
			isPrimary = 1
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO booking_hosts (id, booking_id, user_id, is_primary)
			VALUES (?, ?, ?, ?)`,
			uid.New(), bookingID, hostID, isPrimary); err != nil {
			return nil, fmt.Errorf("booking: insert host: %w", err)
		}
	}

	// Shared-resource hold (migration 00076): if the event type links to a
	// resource pool, one free unit must be claimed inside this same transaction —
	// the overlap count is what keeps two concurrent bookings off the last room.
	if err := s.assignResources(ctx, tx, p.EventTypeID, bookingID, startStr, endStr); err != nil {
		return nil, err
	}

	tz := p.Organizer.IANATimezone
	if tz == "" {
		tz = "UTC"
	}
	locale := p.Organizer.Locale
	if locale == "" {
		locale = "en"
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO booking_attendees (id, booking_id, name, email, iana_timezone, is_organizer, locale, phone)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		uid.New(), bookingID, p.Organizer.Name, p.Organizer.Email, tz, locale, p.Organizer.Phone)
	if err != nil {
		return nil, fmt.Errorf("booking: insert attendee: %w", err)
	}

	for _, ans := range p.Answers {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO booking_answers (id, booking_id, question_id, value)
			VALUES (?, ?, ?, ?)`,
			uid.New(), bookingID, ans.QuestionID, ans.Value)
		if err != nil {
			return nil, fmt.Errorf("booking: insert answer: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("booking: commit: %w", err)
	}

	nowT, _ := time.Parse(time.RFC3339Nano, now)
	return &Booking{
		ID:             bookingID,
		EventTypeID:    p.EventTypeID,
		HostID:         chosenHost,
		StartAt:        p.StartAt.UTC(),
		EndAt:          p.EndAt.UTC(),
		Status:         "confirmed",
		ApprovalState:  approvalState,
		LocationValue:  p.LocationValue,
		LocationType:   p.LocationType,
		InviteDelivery: inviteDelivery,
		GuestNote:      p.GuestNote,
		CreatedAt:      nowT,
		UpdatedAt:      nowT,
	}, nil
}

// clearNeedsSync drops reschedule-drift flags when a booking is cancelled: the
// reschedule reconciler only sweeps confirmed bookings, so without this a flag
// set before the cancel would sit forever — never cleared, never acted on.
func (s *Service) clearNeedsSync(ctx context.Context, bookingID string) {
	_, _ = s.db.ExecContext(ctx,
		`UPDATE booking_hosts SET needs_sync = 0 WHERE booking_id = ?`, bookingID)
}

// Cancel marks a booking as cancelled. hostID must match the booking's host_id
// so that one user cannot cancel another user's bookings. Returns ErrNotFound
// if the booking does not exist or belongs to a different host, and
// ErrAlreadyCancelled if it is already in that state.
func (s *Service) Cancel(ctx context.Context, hostID, id, reason string) error {
	b, err := scanBooking(s.db.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ? AND host_id = ?`, id, hostID))
	if err != nil {
		return err
	}
	if b.Status == "cancelled" {
		return ErrAlreadyCancelled
	}
	if !b.EndAt.After(time.Now().UTC()) {
		return ErrBookingEnded
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE bookings
		SET status = 'cancelled', cancellation_reason = ?, updated_at = ?
		WHERE id = ? AND host_id = ? AND status != 'cancelled'`,
		reason, now, id, hostID)
	if err != nil {
		return fmt.Errorf("booking: cancel: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("booking: cancel rows: %w", err)
	}
	if n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM bookings WHERE id = ? AND host_id = ?`, id, hostID).Scan(&exists); err != nil {
			return fmt.Errorf("booking: cancel existence check: %w", err)
		}
		if exists == 0 {
			return ErrNotFound
		}
		return ErrAlreadyCancelled
	}
	s.clearNeedsSync(ctx, id)
	return nil
}

// CancelByID cancels a booking regardless of host — for admin actions such as
// resolving a departing member's meetings during archiving. Ownership is
// enforced by the caller (admin check in the handler), not here.
func (s *Service) CancelByID(ctx context.Context, id, reason string) error {
	b, err := scanBooking(s.db.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ?`, id))
	if err != nil {
		return err
	}
	if b.Status == "cancelled" {
		return ErrAlreadyCancelled
	}
	if !b.EndAt.After(time.Now().UTC()) {
		return ErrBookingEnded
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE bookings
		SET status = 'cancelled', cancellation_reason = ?, updated_at = ?
		WHERE id = ? AND status != 'cancelled'`,
		reason, now, id)
	if err != nil {
		return fmt.Errorf("booking: cancel by id: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM bookings WHERE id = ?`, id).Scan(&exists); err != nil {
			return fmt.Errorf("booking: cancel by id existence check: %w", err)
		}
		if exists == 0 {
			return ErrNotFound
		}
		return ErrAlreadyCancelled
	}
	s.clearNeedsSync(ctx, id)
	return nil
}

// bookingColumns is the column list scanBooking expects, in order — shared by every
// query that loads a full Booking, so a schema change (a column added/removed) is
// one edit instead of five.
const bookingColumns = `id, event_type_id, host_id, start_at, end_at, status,
	       COALESCE(cancellation_reason, ''), COALESCE(location_value, ''),
	       created_at, updated_at,
	       payment_status, amount_paid_cents, amount_paid_currency, location_type,
	       confirm_failed, invite_delivery, approval_state,
	       COALESCE(guest_note, ''), COALESCE(host_note, '')`

// hostBusy reports whether hostID has any non-cancelled booking overlapping
// [start, end) — the double-booking invariant every write path (Create, Reschedule,
// ReassignHost) must check before committing a time change. A host is busy if they
// attend ANY overlapping booking, primary or not, so this joins booking_hosts rather
// than matching bookings.host_id (which would miss a Group/fixed-host attendee).
// excludeBookingID excludes the booking being modified from its own overlap check
// (Reschedule/ReassignHost); pass "" when there's no booking yet to exclude (Create).
func hostBusy(ctx context.Context, tx *sql.Tx, hostID, start, end, excludeBookingID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM bookings b
		JOIN booking_hosts bh ON bh.booking_id = b.id
		WHERE (bh.user_id = ? OR EXISTS (
            SELECT 1 FROM connection_calendars checked
            JOIN connection_calendars destination
              ON destination.provider = checked.provider
             AND destination.account_email = checked.account_email
             AND destination.calendar_id = checked.calendar_id
            WHERE checked.user_id = ? AND checked.check_conflicts = 1
              AND destination.user_id = bh.user_id AND destination.is_destination = 1
        )) AND b.status != 'cancelled' AND b.id != ?
          -- Approval holds (migration 00074): declined/expired never block; pending
          -- blocks only while the event type's pending_blocks_slot is on.
          AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
          AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
              SELECT 1 FROM event_types etx
              WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
		  AND b.start_at < ? AND b.end_at > ?`,
		hostID, hostID, excludeBookingID, end, start).Scan(&n)
	return n > 0, err
}

// Get returns a single booking by ID.
func (s *Service) Get(ctx context.Context, id string) (*Booking, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ?`, id)
	return scanBooking(row)
}

// ListByHost returns all non-cancelled bookings a user is hosting, ordered by
// start time. A user "hosts" a booking if they are the primary host (host_id) OR
// any assigned host in booking_hosts — so Group attendees (required or optional,
// not just the primary) see meetings they're on, not only the ones they lead.
//
// Unbounded: prefer List with a Limit for anything user-facing.
func (s *Service) ListByHost(ctx context.Context, hostID string) ([]Booking, error) {
	return s.List(ctx, ListFilter{ViewerID: hostID})
}

// ListAll returns every non-cancelled booking in the workspace, ordered by start
// time (matching ListByHost). For the admin/owner "All bookings" view — callers
// must gate this on the admin role.
//
// Unbounded: prefer List with a Limit for anything user-facing.
func (s *Service) ListAll(ctx context.Context) ([]Booking, error) {
	return s.List(ctx, ListFilter{})
}

// IssueManageToken generates a cryptographically random manage token for a
// booking, stores its SHA-256 hash in booking_manage_tokens, and returns the
// raw hex token (shown once, embedded in emails). Tokens expire in 60 days.
func (s *Service) IssueManageToken(ctx context.Context, bookingID string) (string, error) {
	rawHex, hash, expiresAt, err := generateManageToken()
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO booking_manage_tokens (token_hash, booking_id, expires_at)
		VALUES (?, ?, ?)`, hash, bookingID, expiresAt); err != nil {
		return "", fmt.Errorf("booking: insert manage token: %w", err)
	}
	return rawHex, nil
}

// manageTokenTTL is how long an issued/rotated manage-link token stays valid.
const manageTokenTTL = 60 * 24 * time.Hour

// generateManageToken produces a new manage-token: a random 32-byte value (returned
// hex-encoded as rawHex, given to the recipient in their manage link) and its
// SHA-256 hash (hash, the only form stored in the DB) plus its expiry. Pure and
// side-effect-free — callers do their own DB write with the returned values, so
// IssueManageToken and RotateManageToken share exactly one implementation of the
// token format/TTL instead of two.
func generateManageToken() (rawHex, hash, expiresAt string, err error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", "", "", fmt.Errorf("booking: generate token: %w", err)
	}
	rawHex = hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(rawHex))
	hash = hex.EncodeToString(sum[:])
	expiresAt = time.Now().UTC().Add(manageTokenTTL).Format(time.RFC3339)
	return rawHex, hash, expiresAt, nil
}

// ValidateManageToken looks up a manage token by its hash and returns the
// associated booking. Returns ErrTokenNotFound if the token is missing or
// expired.
func (s *Service) ValidateManageToken(ctx context.Context, rawToken string) (*Booking, error) {
	sum := sha256.Sum256([]byte(rawToken))
	hash := hex.EncodeToString(sum[:])
	now := time.Now().UTC().Format(time.RFC3339)

	var bookingID string
	err := s.db.QueryRowContext(ctx, `
		SELECT booking_id FROM booking_manage_tokens
		WHERE token_hash = ? AND expires_at > ?`, hash, now).Scan(&bookingID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("booking: validate token: %w", err)
	}
	return s.Get(ctx, bookingID)
}

// pickRotationHost chooses one free rotation host per strategy. free must already
// be in priority order (lowest priority number first). "priority" takes the first
// free host; "even" (and "soonest", which has no meaning once the slot is fixed)
// take the least-loaded one.
func pickRotationHost(ctx context.Context, tx *sql.Tx, eventTypeID, strategy string, free []string, now string) (string, error) {
	if strategy == "priority" {
		return free[0], nil
	}
	return leastLoadedHost(ctx, tx, eventTypeID, free, now)
}

// leastLoadedHost returns the candidate with the fewest upcoming (non-cancelled,
// not-yet-ended) bookings for this event type — even-distribution round-robin.
// Ties are broken by the order of candidates (caller passes them in priority order).
func leastLoadedHost(ctx context.Context, tx *sql.Tx, eventTypeID string, candidates []string, now string) (string, error) {
	ph := make([]string, len(candidates))
	args := make([]any, 0, len(candidates)+2)
	args = append(args, eventTypeID, now)
	for i, c := range candidates {
		ph[i] = "?"
		args = append(args, c)
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT bh.user_id, COUNT(DISTINCT b.id) FROM bookings b
		JOIN booking_hosts bh ON bh.booking_id = b.id
		WHERE b.event_type_id = ? AND b.status != 'cancelled' AND b.end_at > ?
		  AND bh.user_id IN (`+strings.Join(ph, ",")+`)
		GROUP BY bh.user_id`, args...) // #nosec G202 -- ph is a fixed slice of literal "?" placeholders (one per candidate above); every value is bound via args..., never concatenated into the SQL text
	if err != nil {
		return "", fmt.Errorf("booking: load host loads: %w", err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var hid string
		var n int
		if err := rows.Scan(&hid, &n); err != nil {
			return "", err
		}
		counts[hid] = n
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	best := candidates[0]
	bestN := counts[best]
	for _, c := range candidates[1:] {
		if counts[c] < bestN {
			bestN = counts[c]
			best = c
		}
	}
	return best, nil
}

// Reschedule moves a booking to a new start/end time inside a transaction.
// Returns ErrNotFound if the booking doesn't exist, ErrAlreadyCancelled if
// it is cancelled, and ErrDoubleBooked if the new slot overlaps another
// confirmed booking for the same host.
func (s *Service) Reschedule(ctx context.Context, bookingID string, newStart, newEnd time.Time) (*Booking, error) {
	startStr := newStart.UTC().Format(time.RFC3339Nano)
	endStr := newEnd.UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("booking: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	b, err := scanBooking(tx.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ?`, bookingID))
	if err != nil {
		return nil, err
	}
	if b.Status == "cancelled" {
		return nil, ErrAlreadyCancelled
	}

	if !b.EndAt.After(time.Now().UTC()) {
		return nil, ErrBookingEnded
	}
	if b.ApprovalState == ApprovalDeclined || b.ApprovalState == ApprovalExpired {
		return nil, ErrApprovalState
	}

	// Every host on this booking keeps their seat through a reschedule, so each
	// must be free at the new time — not just the primary.
	hostIDs, err := bookingHostIDs(ctx, tx, bookingID, b.HostID)
	if err != nil {
		return nil, err
	}
	for _, hid := range hostIDs {
		busy, err := hostBusy(ctx, tx, hid, startStr, endStr, bookingID)
		if err != nil {
			return nil, fmt.Errorf("booking: reschedule overlap: %w", err)
		}
		if busy {
			return nil, ErrDoubleBooked
		}
	}

	// A move must also satisfy everything Create enforced: the event type's
	// frequency caps and its resource pool at the new time. The booker reaches
	// this path with just a manage token, so skipping these would let them move
	// into an exhausted pool or a capped day.
	if err := s.recheckCapacity(ctx, tx, b, hostIDs, newStart, startStr, endStr); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
		UPDATE bookings SET start_at = ?, end_at = ?, updated_at = ? WHERE id = ?`,
		startStr, endStr, now, bookingID); err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrDoubleBooked
		}
		return nil, fmt.Errorf("booking: reschedule update: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("booking: reschedule commit: %w", err)
	}

	b.StartAt = newStart.UTC()
	b.EndAt = newEnd.UTC()
	if t, err := time.Parse(time.RFC3339Nano, now); err == nil {
		b.UpdatedAt = t
	}
	return b, nil
}

// ReassignHost moves a booking to a different host inside a transaction,
// checking the new host is free at the booking's time. Returns ErrNotFound if
// the booking doesn't exist, ErrAlreadyCancelled if it is cancelled, and
// ErrDoubleBooked if the new host already has an overlapping confirmed booking.
// Reassigning to the current host is a no-op that returns the booking unchanged.
func (s *Service) ReassignHost(ctx context.Context, bookingID, newHostID string) (*Booking, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("booking: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	b, err := scanBooking(tx.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ?`, bookingID))
	if err != nil {
		return nil, err
	}
	if b.Status == "cancelled" {
		return nil, ErrAlreadyCancelled
	}
	if b.HostID == newHostID {
		return b, nil // already this host — nothing to do
	}

	startStr := b.StartAt.UTC().Format(time.RFC3339Nano)
	endStr := b.EndAt.UTC().Format(time.RFC3339Nano)

	// The new host must be free at this time across everything they attend.
	busy, err := hostBusy(ctx, tx, newHostID, startStr, endStr, bookingID)
	if err != nil {
		return nil, fmt.Errorf("booking: reassign overlap: %w", err)
	}
	if busy {
		return nil, ErrDoubleBooked
	}

	var seated int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM booking_hosts WHERE booking_id = ? AND user_id = ? AND is_primary = 0`,
		bookingID, newHostID).Scan(&seated); err != nil {
		return nil, fmt.Errorf("booking: reassign seat check: %w", err)
	}
	if seated > 0 {
		return nil, ErrHostAlreadyAssigned
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
		UPDATE bookings SET host_id = ?, updated_at = ? WHERE id = ?`,
		newHostID, now, bookingID); err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrDoubleBooked
		}
		return nil, fmt.Errorf("booking: reassign update: %w", err)
	}

	// Move the primary seat in the same transaction. hostBusy reads booking_hosts, so a
	// booking whose host_id moved while its seat did not left the new host looking free
	// (bookable twice at this time) and the old host blocked; this used to run after the
	// commit, with a failure only logged. The calendar event belonged to the old host, so
	// its ids go too - the caller cancels it and writes the new host's.
	res, err := tx.ExecContext(ctx, `
		UPDATE booking_hosts SET user_id = ?, external_event_id = NULL,
		       external_calendar_id = NULL, external_provider = '', needs_sync = 0
		WHERE booking_id = ? AND is_primary = 1`, newHostID, bookingID)
	if err != nil {
		return nil, fmt.Errorf("booking: reassign seat: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 { // legacy booking with no booking_hosts rows
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO booking_hosts (id, booking_id, user_id, is_primary) VALUES (?, ?, ?, 1)`,
			uid.New(), bookingID, newHostID); err != nil {
			return nil, fmt.Errorf("booking: reassign seat insert: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("booking: reassign commit: %w", err)
	}

	b.HostID = newHostID
	if t, err := time.Parse(time.RFC3339Nano, now); err == nil {
		b.UpdatedAt = t
	}
	return b, nil
}

// CancelByToken cancels a booking authenticated by a manage token.
// Unlike Cancel, it does not require host authentication.
func (s *Service) CancelByToken(ctx context.Context, rawToken, reason string) (*Booking, error) {
	b, err := s.ValidateManageToken(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	if b.Status == "cancelled" {
		return nil, ErrAlreadyCancelled
	}
	if !b.EndAt.After(time.Now().UTC()) {
		return nil, ErrBookingEnded
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE bookings SET status = 'cancelled', cancellation_reason = ?, updated_at = ?
		WHERE id = ? AND status != 'cancelled'`,
		reason, now, b.ID)
	if err != nil {
		return nil, fmt.Errorf("booking: cancel by token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// A concurrent cancel won the race between our status check and this UPDATE.
		return nil, ErrAlreadyCancelled
	}
	b.Status = "cancelled"
	b.CancellationReason = reason
	if t, err := time.Parse(time.RFC3339Nano, now); err == nil {
		b.UpdatedAt = t
	}
	s.clearNeedsSync(ctx, b.ID)
	return b, nil
}

// RotateManageToken invalidates all existing manage tokens for a booking and
// issues a fresh one atomically. Called after a reschedule so that the original
// confirmation-email link cannot be reused or undo the new time.
func (s *Service) RotateManageToken(ctx context.Context, bookingID string) (string, error) {
	rawHex, hash, expiresAt, err := generateManageToken()
	if err != nil {
		return "", err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("booking: rotate token begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM booking_manage_tokens WHERE booking_id = ?`, bookingID); err != nil {
		return "", fmt.Errorf("booking: delete old tokens: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO booking_manage_tokens (token_hash, booking_id, expires_at)
		VALUES (?, ?, ?)`, hash, bookingID, expiresAt); err != nil {
		return "", fmt.Errorf("booking: insert rotated token: %w", err)
	}
	return rawHex, tx.Commit()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanBooking(s scanner) (*Booking, error) {
	var b Booking
	var startStr, endStr, createdStr, updatedStr string
	var confirmFailed int

	err := s.Scan(
		&b.ID, &b.EventTypeID, &b.HostID,
		&startStr, &endStr, &b.Status,
		&b.CancellationReason, &b.LocationValue,
		&createdStr, &updatedStr,
		&b.PaymentStatus, &b.AmountPaidCents, &b.AmountPaidCurrency, &b.LocationType,
		&confirmFailed, &b.InviteDelivery, &b.ApprovalState,
		&b.GuestNote, &b.HostNote,
	)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("booking: scan: %w", err)
	}

	var parseErr error
	if b.StartAt, parseErr = time.Parse(time.RFC3339Nano, startStr); parseErr != nil {
		return nil, fmt.Errorf("booking: parse start_at %q: %w", startStr, parseErr)
	}
	if b.EndAt, parseErr = time.Parse(time.RFC3339Nano, endStr); parseErr != nil {
		return nil, fmt.Errorf("booking: parse end_at %q: %w", endStr, parseErr)
	}
	if b.CreatedAt, parseErr = time.Parse(time.RFC3339Nano, createdStr); parseErr != nil {
		return nil, fmt.Errorf("booking: parse created_at %q: %w", createdStr, parseErr)
	}
	if b.UpdatedAt, parseErr = time.Parse(time.RFC3339Nano, updatedStr); parseErr != nil {
		return nil, fmt.Errorf("booking: parse updated_at %q: %w", updatedStr, parseErr)
	}
	b.ConfirmFailed = confirmFailed != 0
	return &b, nil
}

// ErrNotPending means an approve/decline found a booking that exists but is not
// waiting for a decision (already decided, or its event type never asked).
var ErrNotPending = errors.New("booking is not pending approval")

// SetApproval decides a pending booking (pending → approved/declined/expired).
// Like Cancel, hostID scopes the write so one host cannot decide another's
// request; "" means unscoped (admin or the expiry worker). The
// approval_state='pending' clause makes double-decide races harmless: the loser
// gets ErrNotPending, never a double confirmation.
func (s *Service) SetApproval(ctx context.Context, hostID, id, state string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("booking: set approval begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	b, err := scanBooking(tx.QueryRowContext(ctx, `SELECT `+bookingColumns+` FROM bookings WHERE id = ?`, id))
	if err != nil {
		return err
	}
	if hostID != "" {
		var seated int
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM event_type_hosts WHERE event_type_id = ? AND user_id = ?)
			       OR ? = ?`, b.EventTypeID, hostID, b.HostID, hostID).Scan(&seated); err != nil {
			return fmt.Errorf("booking: approval host check: %w", err)
		}
		if seated == 0 {
			return ErrNotFound
		}
	}
	// Cancel leaves approval_state='pending' behind — a cancelled request must
	// never be "approved" back into an active booking.
	if b.Status == "cancelled" {
		return ErrAlreadyCancelled
	}

	// Approving turns the request into a live booking. A non-blocking pending
	// request (pending_blocks_slot=0) could overlap bookings confirmed while it
	// waited, so re-run Create's checks — host busy, frequency caps, resource
	// capacity — excluding the booking itself.
	if state == ApprovalApproved {
		hostIDs, err := bookingHostIDs(ctx, tx, id, b.HostID)
		if err != nil {
			return err
		}
		startStr := b.StartAt.UTC().Format(time.RFC3339Nano)
		endStr := b.EndAt.UTC().Format(time.RFC3339Nano)
		for _, hid := range hostIDs {
			busy, err := hostBusy(ctx, tx, hid, startStr, endStr, id)
			if err != nil {
				return fmt.Errorf("booking: approval overlap check: %w", err)
			}
			if busy {
				return ErrDoubleBooked
			}
		}
		if err := s.recheckCapacity(ctx, tx, b, hostIDs, b.StartAt, startStr, endStr); err != nil {
			return err
		}
	}

	hostScope := ` AND (host_id = ? OR EXISTS (
		SELECT 1 FROM event_type_hosts eth
		WHERE eth.event_type_id = bookings.event_type_id AND eth.user_id = ?))`
	args := []any{state, now, id, hostID, hostID}
	if hostID == "" {
		hostScope = ""
		args = args[:3]
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE bookings SET approval_state = ?, updated_at = ?
		WHERE id = ? AND approval_state = 'pending'`+hostScope, args...)
	if err != nil {
		return fmt.Errorf("booking: set approval: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Existence and host scope were verified above; the only way to affect
		// zero rows now is a booking that is not pending.
		return ErrNotPending
	}
	return tx.Commit()
}

// Claim lets a watcher of the booking's event type take a seat on the booking
// (migration 00078): they are inserted into booking_hosts as a non-primary
// host. The caller must watch the event type and be free during the booking;
// the booking must be upcoming, not cancelled, and approved (or not require approval).
// Claiming a booking the caller already hosts returns
// ErrHostAlreadyAssigned; the UNIQUE(booking_id, user_id) constraint is the
// backstop if two claims race.
func (s *Service) Claim(ctx context.Context, userID, bookingID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("booking: claim begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck
	var etID, status, startStr, endStr, approvalState string
	var watching, alreadyHost int
	err = tx.QueryRowContext(ctx, `
		SELECT b.event_type_id, b.status, b.start_at, b.end_at, b.approval_state,
		       EXISTS (SELECT 1 FROM event_type_watchers etw
		               WHERE etw.event_type_id = b.event_type_id AND etw.user_id = ?),
		       EXISTS (SELECT 1 FROM booking_hosts bh
		               WHERE bh.booking_id = b.id AND bh.user_id = ?)
		FROM bookings b WHERE b.id = ?`, userID, userID, bookingID).
		Scan(&etID, &status, &startStr, &endStr, &approvalState, &watching, &alreadyHost)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("booking: claim lookup: %w", err)
	}
	if watching == 0 {
		return ErrNotWatcher
	}
	if status == "cancelled" {
		return ErrAlreadyCancelled
	}
	endAt, err := time.Parse(time.RFC3339Nano, endStr)
	if err != nil {
		return fmt.Errorf("booking: claim end_at parse: %w", err)
	}
	if !endAt.After(time.Now().UTC()) {
		return ErrBookingEnded
	}
	if approvalState != ApprovalNone && approvalState != ApprovalApproved {
		return ErrApprovalState
	}
	if alreadyHost != 0 {
		return ErrHostAlreadyAssigned
	}
	busy, err := hostBusy(ctx, tx, userID, startStr, endStr, bookingID)
	if err != nil {
		return fmt.Errorf("booking: claim overlap: %w", err)
	}
	if busy {
		return ErrDoubleBooked
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO booking_hosts (id, booking_id, user_id, is_primary, needs_sync)
		VALUES (?, ?, ?, 0, 1)`, uid.New(), bookingID, userID)
	if err != nil {
		if db.IsUniqueViolation(err) {
			return ErrHostAlreadyAssigned
		}
		return fmt.Errorf("booking: claim insert: %w", err)
	}
	return tx.Commit()
}

// SetHostNote writes the host's private note on a booking (migration 00080).
// userID must be one of the booking's hosts (booking_hosts, not just the
// primary) — admins who are not on the booking are deliberately not exempted;
// the empty-userID convention from SetApproval does not apply here because a
// host note with no host caller makes no sense.
func (s *Service) SetHostNote(ctx context.Context, userID, bookingID, note string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE bookings SET host_note = ?, updated_at = ?
		WHERE id = ? AND EXISTS (
			SELECT 1 FROM booking_hosts bh
			WHERE bh.booking_id = bookings.id AND bh.user_id = ?)`,
		note, time.Now().UTC().Format(time.RFC3339Nano), bookingID, userID)
	if err != nil {
		return fmt.Errorf("booking: set host note: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// memberOverLimit reports whether hostID has already reached the per-member
// frequency caps (migration 00077, limit_per_member=1) for the windows
// containing startAt — counted across ALL event types via booking_hosts,
// because "a doctor takes at most N patients a day" is a property of the
// person, not of one service. Returns false for empty limits or when the
// event type isn't in per-member mode, so callers can invoke it blindly.
func (s *Service) memberOverLimit(ctx context.Context, tx *sql.Tx, hostID string, l FrequencyLimits, startAt time.Time, excludeBookingID string) (bool, error) {
	if !l.PerMember || !l.Any() {
		return false, nil
	}
	for _, w := range l.Windows(startAt) {
		var n int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM bookings b
			JOIN booking_hosts bh ON bh.booking_id = b.id AND bh.user_id = ?
			WHERE b.status != 'cancelled' AND b.id != ?
			  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
			  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
			      SELECT 1 FROM event_types etx
			      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
			  AND b.start_at >= ? AND b.start_at < ?`,
			hostID, excludeBookingID,
			w.Start.Format(time.RFC3339Nano), w.End.Format(time.RFC3339Nano)).Scan(&n); err != nil {
			return false, err
		}
		if n >= w.Cap {
			return true, nil
		}
	}
	return false, nil
}

// frequencyOverLimit runs the event-type (non-per-member) day/week/month/year
// cap count Create performs — extracted so Reschedule and SetApproval can re-run
// the identical check for a booking that already exists. excludeBookingID keeps
// that booking from counting against itself ("" when there is none, as in
// Create before insert).
func frequencyOverLimit(ctx context.Context, tx *sql.Tx, eventTypeID string, l FrequencyLimits, startAt time.Time, excludeBookingID string) (bool, error) {
	for _, w := range l.Windows(startAt) {
		var n int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM bookings b
			WHERE b.event_type_id = ? AND b.status != 'cancelled' AND b.id != ?
			  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
			  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
			      SELECT 1 FROM event_types etx
			      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
			  AND b.start_at >= ? AND b.start_at < ?`,
			eventTypeID, excludeBookingID,
			w.Start.Format(time.RFC3339Nano), w.End.Format(time.RFC3339Nano)).Scan(&n); err != nil {
			return false, fmt.Errorf("booking: frequency-limit check: %w", err)
		}
		if n >= w.Cap {
			return true, nil
		}
	}
	return false, nil
}

// loadEventTypeLimits reads the event type's frequency caps inside a
// transaction — Reschedule/SetApproval don't receive them from the caller the
// way Create does via CreateParams, so they load the stored values themselves.
func loadEventTypeLimits(ctx context.Context, tx *sql.Tx, eventTypeID string) (FrequencyLimits, error) {
	var l FrequencyLimits
	var day, week, month, year sql.NullInt64
	var perMember int
	err := tx.QueryRowContext(ctx, `
		SELECT limit_per_day, limit_per_week, limit_per_month, limit_per_year, limit_per_member
		FROM event_types WHERE id = ?`, eventTypeID).
		Scan(&day, &week, &month, &year, &perMember)
	if err != nil {
		return l, fmt.Errorf("booking: load event type limits: %w", err)
	}
	l.PerDay = int(day.Int64)
	l.PerWeek = int(week.Int64)
	l.PerMonth = int(month.Int64)
	l.PerYear = int(year.Int64)
	l.PerMember = perMember != 0
	return l, nil
}

// bookingHostIDs returns every attending host of a booking (booking_hosts),
// falling back to the primary host_id for legacy rows written before
// booking_hosts existed. Reads the full list before any follow-up queries on
// the same tx (single-connection pool).
func bookingHostIDs(ctx context.Context, tx *sql.Tx, bookingID, fallbackHostID string) ([]string, error) {
	hostRows, err := tx.QueryContext(ctx, `SELECT user_id FROM booking_hosts WHERE booking_id = ?`, bookingID)
	if err != nil {
		return nil, fmt.Errorf("booking: load hosts: %w", err)
	}
	var hostIDs []string
	for hostRows.Next() {
		var u string
		if err := hostRows.Scan(&u); err != nil {
			hostRows.Close() // #nosec G104 -- already returning the scan error; nothing more actionable
			return nil, fmt.Errorf("booking: load hosts scan: %w", err)
		}
		hostIDs = append(hostIDs, u)
	}
	hostRows.Close() // #nosec G104 -- rows already fully consumed above; nothing actionable on close error
	if len(hostIDs) == 0 {
		hostIDs = []string{fallbackHostID}
	}
	return hostIDs, nil
}

// recheckCapacity re-runs Create's capacity gates for a booking that already
// exists — used by Reschedule (new time) and SetApproval (a non-blocking
// pending request that overlapped other bookings while it waited). Per-member
// limits count each attending host; otherwise the event-type windows count.
// The booking itself is excluded from every count. Resource claims are
// revalidated by ensureResources: kept when still valid, reallocated when not.
func (s *Service) recheckCapacity(ctx context.Context, tx *sql.Tx, b *Booking, hostIDs []string, startAt time.Time, startStr, endStr string) error {
	limits, err := loadEventTypeLimits(ctx, tx, b.EventTypeID)
	if err != nil {
		return err
	}
	if limits.PerMember {
		for _, hostID := range hostIDs {
			capped, err := s.memberOverLimit(ctx, tx, hostID, limits, startAt, b.ID)
			if err != nil {
				return fmt.Errorf("booking: member limit check: %w", err)
			}
			if capped {
				return ErrFrequencyLimitReached
			}
		}
	} else {
		over, err := frequencyOverLimit(ctx, tx, b.EventTypeID, limits, startAt, b.ID)
		if err != nil {
			return err
		}
		if over {
			return ErrFrequencyLimitReached
		}
	}
	return s.ensureResources(ctx, tx, b.EventTypeID, b.ID, startStr, endStr)
}

// ensureResources keeps the booking's existing resource claim when the claimed
// unit still has capacity at the given time; otherwise the claim is released
// and a free unit re-allocated from the event type's pool (same pick-first-free
// as Create). ErrDoubleBooked when the pool is exhausted at the new time.
func (s *Service) ensureResources(ctx context.Context, tx *sql.Tx, eventTypeID, bookingID, startStr, endStr string) error {
	var claimed string
	err := tx.QueryRowContext(ctx, `
		SELECT br.resource_id FROM booking_resources br
		JOIN event_type_resources etr
		  ON etr.resource_id = br.resource_id AND etr.event_type_id = ?
		WHERE br.booking_id = ?`, eventTypeID, bookingID).Scan(&claimed)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("booking: load resource claim: %w", err)
	}
	if claimed != "" {
		var capacity int
		if err := tx.QueryRowContext(ctx,
			`SELECT capacity FROM resources WHERE id = ?`, claimed).Scan(&capacity); err != nil {
			return fmt.Errorf("booking: load claimed resource: %w", err)
		}
		taken, err := resourceTaken(ctx, tx, claimed, bookingID, endStr, startStr)
		if err != nil {
			return err
		}
		if taken < capacity {
			return nil // existing claim still fits — keep it
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM booking_resources WHERE booking_id = ?`, bookingID); err != nil {
			return fmt.Errorf("booking: release resource claim: %w", err)
		}
	}
	return s.assignResources(ctx, tx, eventTypeID, bookingID, startStr, endStr)
}

// resourceTaken counts how many active bookings hold resourceID overlapping
// [startStr, endStr), applying the same approval-state predicate as hostBusy.
// excludeBookingID keeps the booking being rescheduled/approved from counting
// its own existing claim ("" when there is none).
func resourceTaken(ctx context.Context, tx *sql.Tx, resourceID, excludeBookingID, endStr, startStr string) (int, error) {
	var taken int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM booking_resources br
		JOIN bookings b ON b.id = br.booking_id
		WHERE br.resource_id = ? AND b.id != ?
		  AND b.status != 'cancelled'
		  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
		  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
		      SELECT 1 FROM event_types etx
		      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
		  AND b.start_at < ? AND b.end_at > ?`,
		resourceID, excludeBookingID, endStr, startStr).Scan(&taken)
	if err != nil {
		return 0, fmt.Errorf("booking: count resource use: %w", err)
	}
	return taken, nil
}

// assignResources claims a unit from the event type's resource pool inside the
// booking transaction (migration 00076). Event types with no linked resources
// return immediately — the feature is invisible to them. A resource still has
// room when the number of active, overlapping bookings consuming it is below
// its capacity; declined/expired approvals never count, pending requests count
// only while their event type's pending_blocks_slot is on (same rule as
// hostBusy). The first free resource wins; an exhausted pool fails the whole
// create with ErrDoubleBooked so no partial booking escapes the transaction.
func (s *Service) assignResources(ctx context.Context, tx *sql.Tx, eventTypeID, bookingID, startStr, endStr string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT r.id, r.capacity
		FROM event_type_resources etr JOIN resources r ON r.id = etr.resource_id
		WHERE etr.event_type_id = ?
		ORDER BY r.name`, eventTypeID)
	if err != nil {
		return fmt.Errorf("booking: load resource pool: %w", err)
	}
	defer rows.Close()
	type res struct {
		id       string
		capacity int
	}
	var pool []res
	for rows.Next() {
		var r res
		if err := rows.Scan(&r.id, &r.capacity); err != nil {
			return fmt.Errorf("booking: scan resource pool: %w", err)
		}
		pool = append(pool, r)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("booking: resource pool rows: %w", err)
	}
	if len(pool) == 0 {
		return nil
	}
	for _, r := range pool {
		taken, err := resourceTaken(ctx, tx, r.id, "", endStr, startStr)
		if err != nil {
			return err
		}
		if taken < r.capacity {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO booking_resources (booking_id, resource_id)
				VALUES (?, ?)`, bookingID, r.id); err != nil {
				return fmt.Errorf("booking: claim resource: %w", err)
			}
			return nil
		}
	}
	return ErrDoubleBooked
}
