package booking

import (
	"errors"
	"time"
)

var (
	ErrDoubleBooked        = errors.New("booking: time slot is no longer available")
	ErrNotFound            = errors.New("booking: not found")
	ErrAlreadyCancelled    = errors.New("booking: already cancelled")
	ErrTokenNotFound       = errors.New("booking: manage token not found or expired")
	ErrBookingLimitReached = errors.New("booking: active booking limit reached for this invitee")
	// ErrFrequencyLimitReached means the event type's day/week/month/year cap
	// (migration 00077) is already met for the window containing the requested
	// start — or, with per-member limits, every candidate host is over cap.
	ErrFrequencyLimitReached = errors.New("booking: frequency limit reached for this window")
	ErrEmailThrottled        = errors.New("booking: too many bookings from this email address")
	// ErrHostAlreadyAssigned: a reassign targeted a host who already attends the booking
	// (e.g. a collective's co-host). Moving the primary seat onto them would collapse two
	// seats into one, which booking_hosts' UNIQUE(booking_id, user_id) rightly refuses.
	ErrHostAlreadyAssigned = errors.New("booking: host already attends this booking")
	// ErrNotWatcher: a claim attempted by someone not on the event type's
	// watcher list (migration 00078).
	ErrNotWatcher = errors.New("booking: you are not a watcher of this event type")
	// ErrBookingEnded rejects cancellation, rescheduling, or claiming once end_at <= now.
	ErrBookingEnded = errors.New("booking: this booking has already ended")
	// ErrApprovalState rejects lifecycle actions unavailable in the current approval state.
	ErrApprovalState = errors.New("booking: action is not allowed in this approval state")
)

// Who sends a booking's calendar invite to the booker (event_types/bookings.invite_delivery,
// migrations 00068 and 00071).
const (
	// InviteByCalendar: the booker is a guest on each host's calendar event, and the host's
	// provider (Google, Microsoft) emails the invite from the host's own account.
	InviteByCalendar = "calendar"
	// InviteByCalnode: the hosts' events are created without guests, and Calnode sends the
	// invite itself, organized by the instance's sender identity instead of any one host.
	InviteByCalnode = "calnode"
	// InviteByNone: the hosts' events are created without guests, as for InviteByCalnode,
	// but Calnode attaches no invite either. For integrations that deliver the invite
	// themselves; with Calnode's own email set up, the booker's emails still go out.
	InviteByNone = "none"
)

// Approval states (bookings.approval_state, migration 00074). 'none' means the
// event type did not require confirmation — the normal pre-approval behaviour.
const (
	ApprovalNone     = "none"
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDeclined = "declined"
	ApprovalExpired  = "expired"
)

// Booking is a confirmed or cancelled appointment.
type Booking struct {
	ID                 string
	EventTypeID        string
	HostID             string
	StartAt            time.Time
	EndAt              time.Time
	Status             string
	CancellationReason string
	LocationValue      string
	LocationType       string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	PaymentStatus      string // none | pending | paid | refunded | refunding (refund claimed, Stripe call in flight)
	AmountPaidCents    int
	AmountPaidCurrency string
	// ConfirmFailed reports whether the initial confirmation email failed (after
	// retry). Operator-visible via the booking JSON; see migration 00064.
	ConfirmFailed bool
	// ApprovalState is 'none' for event types that don't ask for confirmation.
	// 'pending' bookings hold the slot (when the event type's pending_blocks_slot
	// is on) but their confirmation side-effects are deferred until approval.
	ApprovalState string
	// InviteDelivery is who sent this booking's invite (InviteByCalendar/InviteByCalnode/
	// InviteByNone), fixed at creation; reschedule, cancel and reassign follow it.
	InviteDelivery string
	// GuestNote is the booker's own message written at booking time (migration
	// 00080) — safe to show the booker back and to hosts.
	GuestNote string
	// HostNote is the host's private remark on the booking (migration 00080).
	// It must never leave authed host surfaces: not the public booking GET, not
	// the manage page, not MCP/assistant output.
	HostNote string
}

// Attendee is a participant in a booking (the person who made the booking).
type Attendee struct {
	Name         string
	Email        string
	IANATimezone string
	// Locale is the attendee's resolved page locale at booking time (e.g. "es"), captured
	// once and stored — see internal/db/migrations/00051_booking_attendee_locale.sql for why
	// this can't be reconstructed later. Empty defaults to English at the DB layer.
	Locale string
	// Phone is the attendee's optional SMS number (migration 00079); empty means
	// no SMS is attempted for them.
	Phone string
}

// Answer is a booker's response to a custom event-type question.
type Answer struct {
	QuestionID string
	Value      string
}

// CreateParams is the input to Service.Create.
type CreateParams struct {
	EventTypeID string
	// HostIDs are the candidate hosts. For RoutingMode "round_robin" Create picks
	// ONE free candidate (least-loaded for this event type; the slice order breaks
	// ties). For any other mode every candidate must be free and host_id is set to
	// the first. For Phase A there is a single candidate for fixed.
	HostIDs     []string
	RoutingMode string
	// RequiredHosts always attend and must all be free, in ADDITION to the normal
	// host selection. Used for round_robin "fixed hosts" — a host who joins every
	// booking alongside the rotation pick. (For fixed/collective the attending
	// hosts come through HostIDs, so RequiredHosts is left empty there.)
	RequiredHosts []string
	// RRStrategy chooses the rotation pick for RoutingMode "round_robin":
	// "even" (least-loaded; default), "priority" (lowest-priority-number free host),
	// or "soonest" (falls back to even at assignment time — the slot is already fixed).
	RRStrategy string
	// OptionalHosts attend only if free at booking time; they never block the
	// booking (Group/collective "optional" hosts). Busy ones are simply omitted.
	OptionalHosts []string
	StartAt       time.Time
	EndAt         time.Time
	LocationValue string
	LocationType  string
	Organizer     Attendee
	Answers       []Answer
	// MaxActivePerInvitee caps how many active (upcoming, non-cancelled) bookings
	// the organizer's email may already hold for this event type. 0 = unlimited.
	MaxActivePerInvitee int
	// MaxBookingsPerHour caps how many bookings the organizer's email may create
	// workspace-wide in the trailing hour (cancelled bookings count, so
	// book/cancel/rebook churn is bounded). 0 = unlimited. Checked inside the
	// creation transaction, next to the active cap, so concurrent submissions
	// can't both slip past a read-then-write check.
	MaxBookingsPerHour int
	// InviteDelivery records who sends the booker's calendar invite for this booking:
	// InviteByCalendar (the hosts' connected calendars; the default when empty) or
	// InviteByCalnode (Calnode's own .ics, with the hosts' events created guestless) or
	// InviteByNone (guestless host events and no .ics; the integration sends the invite).
	// Stored on the booking so its reschedule and cancel follow the mode it was created
	// with, not whatever the event type is set to by then.
	InviteDelivery string
	// ApprovalPending inserts the booking with approval_state='pending': the slot is
	// held but the caller must not run confirmation side-effects until it is approved.
	ApprovalPending bool
	// Limits caps how many bookings may START inside the UTC calendar windows
	// containing StartAt (migration 00077). The zero value imposes no caps.
	Limits FrequencyLimits
	// GuestNote is the booker's optional message stored verbatim (migration 00080).
	GuestNote string
}

// FrequencyLimits are the event type's booking-frequency caps. Each window is
// a UTC calendar period containing the requested start: day = UTC date, week =
// ISO week (Mon–Sun), month/year = calendar period. 0 disables that window.
// PerMember changes what is counted: off = bookings of the event type; on =
// bookings per assigned host (via booking_hosts) across ALL event types — the
// clinic rule "a doctor takes at most N patients a day".
type FrequencyLimits struct {
	PerDay    int
	PerWeek   int
	PerMonth  int
	PerYear   int
	PerMember bool
}

// Any reports whether at least one window has a cap.
func (l FrequencyLimits) Any() bool {
	return l.PerDay > 0 || l.PerWeek > 0 || l.PerMonth > 0 || l.PerYear > 0
}

// CappedWindow is a half-open UTC range [Start, End) plus the maximum number
// of bookings allowed to start inside it.
type CappedWindow struct {
	Cap   int
	Start time.Time
	End   time.Time
}

// Windows expands the limits into concrete UTC ranges containing t.
// Only windows with a nonzero cap are returned.
func (l FrequencyLimits) Windows(t time.Time) []CappedWindow {
	t = t.UTC()
	var out []CappedWindow
	if l.PerDay > 0 {
		s := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		out = append(out, CappedWindow{Cap: l.PerDay, Start: s, End: s.AddDate(0, 0, 1)})
	}
	if l.PerWeek > 0 {
		// ISO week: back up to Monday 00:00 UTC.
		weekday := (int(t.Weekday()) + 6) % 7 // Mon=0 … Sun=6
		s := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -weekday)
		out = append(out, CappedWindow{Cap: l.PerWeek, Start: s, End: s.AddDate(0, 0, 7)})
	}
	if l.PerMonth > 0 {
		s := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		out = append(out, CappedWindow{Cap: l.PerMonth, Start: s, End: s.AddDate(0, 1, 0)})
	}
	if l.PerYear > 0 {
		s := time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		out = append(out, CappedWindow{Cap: l.PerYear, Start: s, End: s.AddDate(1, 0, 0)})
	}
	return out
}
