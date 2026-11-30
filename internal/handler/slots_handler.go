package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/slots"
)

type slotJSON struct {
	Start   string   `json:"start"`
	End     string   `json:"end"`
	HostIDs []string `json:"host_ids"`
}

// slotsResult is what computeSlots produces: the bookable slots, the host display map,
// and - only for surfaces that asked and event types that opted in - the starts a
// booking took away.
type slotsResult struct {
	Slots []slotJSON
	Taken []slotJSON
	Hosts map[string]map[string]string
	// ShowsTaken records whether Taken was computed at all, which is not the same
	// question as whether it is empty: an opted-in event type with a clear day has no
	// taken slots and must still render as one that greys them. Relying on the slice
	// being nil does not work, because converting an empty result yields an empty
	// non-nil slice.
	ShowsTaken bool
	// MinNoticeMinutes is the event type's minimum-notice policy; 0 = none.
	MinNoticeMinutes int
	// MinNoticeDates are the days (YYYY-MM-DD, in the requested timezone, so they match
	// the keys the booking surfaces group slots by) on which that policy removed at
	// least one start that was otherwise bookable. It is the only thing a surface needs
	// to decide whether to explain a thin or empty day, and it says nothing about which
	// times or which host - see slots.Result.NoticeGap.
	MinNoticeDates []string
	// Degraded reports that at least one host's external calendar could not be
	// checked, so the busy data behind these slots is incomplete. Booking stays
	// fail-closed (the recheck rejects), but the slots themselves are fail-open —
	// without this flag the page would offer times it cannot sell. Surfaces
	// render t('calendar_degraded_notice') when set.
	Degraded bool
}

// Sentinel errors from computeSlots, so non-HTTP callers (the MCP tools) can map
// failures to their own protocol rather than to HTTP status codes.
var (
	errEventTypeNotFound = errors.New("event type not found")
	errInvalidTimezone   = errors.New("invalid timezone")
	errBadDateRange      = errors.New("from/to must be YYYY-MM-DD and from <= to")
)

// GetSlots handles GET /v1/event-types/{slug}/slots
// Query params:
//
//	from=YYYY-MM-DD  (default: today)
//	to=YYYY-MM-DD    (default: today + max_future_days)
//	tz=IANA/Zone     (default: UTC)
func (h *Handler) GetSlots(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	tzName := r.URL.Query().Get("tz")
	// The public booking page is the one surface that may see taken slots, and only
	// when the event type opted in; computeSlots enforces the second half.
	res, err := h.computeSlots(r.Context(), slug, tzName,
		r.URL.Query().Get("from"), r.URL.Query().Get("to"),
		slotsWanted{Taken: true, NoticeGap: true})
	switch {
	case errors.Is(err, errEventTypeNotFound):
		h.writeError(w, http.StatusNotFound, "event type not found")
		return
	case errors.Is(err, errInvalidTimezone):
		h.writeError(w, http.StatusBadRequest, "invalid tz: "+tzName)
		return
	case errors.Is(err, errBadDateRange):
		h.writeError(w, http.StatusBadRequest, "from/to must be YYYY-MM-DD and from <= to")
		return
	case err != nil:
		h.logger.ErrorContext(r.Context(), "slots", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	body := map[string]any{"slots": res.Slots, "hosts": res.Hosts}
	// Present only when an external calendar check failed mid-computation: the
	// slots may include times a busy calendar would have removed. Surfaces show
	// a warning; absent means fully checked (same absent-vs-empty convention as
	// `taken` and `min_notice` above).
	if res.Degraded {
		body["degraded"] = true
	}
	// Absent rather than empty when the event type has not opted in, so a client can
	// tell "this event type does not show taken times" from "none are taken today".
	if res.ShowsTaken {
		body["taken"] = res.Taken
	}
	// Present whenever the event type sets a minimum notice, with an empty `dates` when
	// the policy happened to remove nothing in this range. Same reasoning as `taken`: a
	// client can tell "there is no such policy" from "the policy cost you nothing here",
	// and only the second is worth explaining. `minutes` lets a client that has no
	// localized label of its own still say something.
	//
	// On why this is NOT behind an opt-in the way show_taken_slots is (#19). This
	// endpoint is public and unauthenticated, and `dates` does disclose something: an
	// empty day is normally ambiguous between "the host does not work then", "the host
	// is fully booked" and "it is inside the notice window", and naming the day resolves
	// that to the third. So a reader learns the host had free working hours on it.
	//
	// It is shipped on by default anyway, for three reasons, and they are written down
	// here so the trade is re-argued rather than rediscovered:
	//
	//   - It is day-granularity. show_taken_slots discloses WHICH HOURS are booked
	//     across the whole visible range; this discloses that one or two days near now
	//     contained at least one free start. That is a much smaller statement.
	//   - It is bounded by the notice window, which is a day or two, not the calendar.
	//   - Most of it is already derivable. min_notice_minutes ships on the public event
	//     type payload, so any client can compute the window itself from `now`. The only
	//     genuinely new bit is that the host was free somewhere inside it.
	//
	// The deciding argument is that gating it would default the feature to off, and a
	// feature whose entire purpose is to explain an empty screen is worth nothing when
	// it is off. If that balance ever changes - a deployment fronting private internal
	// calendars, say - the gate belongs on the event type next to show_taken_slots, not
	// here.
	if res.MinNoticeMinutes > 0 {
		dates := res.MinNoticeDates
		if dates == nil {
			dates = []string{}
		}
		body["min_notice"] = map[string]any{
			"minutes": res.MinNoticeMinutes,
			"dates":   dates,
		}
	}
	h.writeJSON(w, http.StatusOK, body)
}

// slotsWanted selects the optional outputs of a slots computation. Both cost real work
// and both are public-booking-surface concerns, so every caller says what it needs
// rather than paying for the maximum.
//
// The agent-facing callers (the MCP tool, the booking assistant) want NEITHER, and for
// different reasons. Taken slots are times an agent would eventually offer with nothing
// in the payload to mark them unbookable. The notice gap is a presentation aid for a
// human staring at a thin calendar; an agent is handed only bookable times and has
// nothing to explain.
type slotsWanted struct {
	// Taken asks for the starts a booking or calendar conflict removed. Still subject
	// to the event type's own show_taken_slots opt-in.
	Taken bool
	// NoticeGap asks which days the minimum-notice rule took a bookable start from.
	NoticeGap bool
}

// computeSlots returns the bookable slots (and the candidate hosts' display map) for
// an active+public event type over the given optional date range, in tzName. It's
// the shared core behind the REST GetSlots handler and the MCP get_available_slots
// tool. tzName "" → UTC; fromStr/toStr "" → today / the max-future cap. Returns one
// of the sentinel errors above on bad input, or a wrapped error on internal failure.
func (h *Handler) computeSlots(ctx context.Context, slug, tzName, fromStr, toStr string, want slotsWanted) (slotsResult, error) {
	et, err := h.loadBookableEventType(ctx, slug)
	if err != nil {
		return slotsResult{}, err
	}

	if tzName == "" {
		tzName = "UTC"
	}
	bookerTZ, err := time.LoadLocation(tzName)
	if err != nil {
		return slotsResult{}, errInvalidTimezone
	}

	now := time.Now().UTC()
	dateFrom, dateTo, ok := parseDateRangeStr(fromStr, toStr, now, et.MaxFutureDays)
	if !ok {
		return slotsResult{}, errBadDateRange
	}

	// Resolve the host pool for this event type by routing mode. Round-robin
	// offers a slot if any rotation host is free; fixed/collective gate on the
	// required hosts. Archived hosts are already excluded by resolveEventTypeHosts.
	hosts, err := h.resolveEventTypeHosts(ctx, et.ID)
	if err != nil {
		return slotsResult{}, fmt.Errorf("resolve event-type hosts: %w", err)
	}
	// Pool the hosts that gate this event's slots, tagged with the role the engine
	// needs. Round-robin: required (fixed, always attend) + rotation (pick one).
	// fixed/collective: the required hosts (all must be free).
	type poolHost struct{ id, role string }
	var pool []poolHost
	for _, hh := range hosts {
		if et.RoutingMode == "round_robin" {
			if hh.Role == "rotation" || hh.Role == "required" {
				pool = append(pool, poolHost{hh.UserID, hh.Role})
			}
		} else if hh.Role == "required" { // fixed + collective gate on required hosts
			pool = append(pool, poolHost{hh.UserID, hh.Role})
		}
	}
	if len(pool) == 0 {
		// No bookable hosts (e.g. all archived, or a round-robin with no rotation
		// members) — offer nothing rather than erroring. The notice policy still travels,
		// so the response shape doesn't depend on how the day turned out.
		res := slotsResult{Slots: []slotJSON{}, Hosts: map[string]map[string]string{}}
		if want.NoticeGap {
			res.MinNoticeMinutes = et.MinNoticeMinutes
		}
		return res, nil
	}

	// Load each host's availability concurrently. The slow part is the Google
	// Calendar free/busy round-trip (one per host); fetching them in parallel turns
	// N sequential network calls into ~one call's latency. The DB queries inside
	// serialize on the single-connection pool (fast) — only the network overlaps.
	hostAvails := make([]slots.HostAvailability, len(pool))
	errsByHost := make([]error, len(pool))
	degradedByHost := make([]bool, len(pool))
	var wg sync.WaitGroup
	for i, ph := range pool {
		wg.Add(1)
		go func(i int, ph poolHost) {
			defer wg.Done()
			ha, degraded, err := h.hostAvailability(ctx, ph.id, et.ID, dateFrom, dateTo)
			if err != nil {
				errsByHost[i] = err
				return
			}
			ha.Role = ph.role
			hostAvails[i] = ha
			degradedByHost[i] = degraded
		}(i, ph)
	}
	wg.Wait()
	for i, err := range errsByHost {
		if err != nil {
			return slotsResult{}, fmt.Errorf("load host availability (host %s): %w", pool[i].id, err)
		}
	}
	degraded := false
	for _, d := range degradedByHost {
		degraded = degraded || d
	}

	// Resource pool (migration 00076): when every linked resource is exhausted at
	// a time, no host can serve it — mark that window busy on every host so the
	// engine drops the slot regardless of routing mode.
	resBusy, err := h.resourceBusyIntervals(ctx, et.ID, dateFrom, dateTo)
	if err != nil {
		return slotsResult{}, fmt.Errorf("resource availability: %w", err)
	}
	if len(resBusy) > 0 {
		for i := range hostAvails {
			hostAvails[i].Busy = append(hostAvails[i].Busy, resBusy...)
		}
	}

	req := slots.Request{
		Context: ctx,
		Event: slots.EventConfig{
			DurationMinutes:     et.DurationMinutes,
			SlotIntervalMinutes: et.SlotIntervalMinutes,
			BufferBeforeMinutes: et.BufferBeforeMinutes,
			BufferAfterMinutes:  et.BufferAfterMinutes,
			MinNoticeMinutes:    et.MinNoticeMinutes,
			MaxFutureDays:       et.MaxFutureDays,
			RoutingMode:         et.RoutingMode,
		},
		Hosts:    hostAvails,
		DateFrom: dateFrom,
		DateTo:   dateTo,
		BookerTZ: bookerTZ,
		Now:      now,
	}

	// Taken slots are produced only when the caller asked for them AND this event type
	// opted in. GenerateWithTaken walks the range a second time with busy ignored, so
	// it is not free, and it returns exactly the information the default must withhold.
	showsTaken := want.Taken && et.ShowTakenSlots
	result, err := slots.GenerateDetailed(req, slots.Extras{Taken: showsTaken, NoticeGap: want.NoticeGap})
	if err != nil {
		return slotsResult{}, fmt.Errorf("slots generate: %w", err)
	}

	// Host metadata (name + avatar) for the candidate pool, so the booking page can
	// show whose face goes with each slot's host_ids (round-robin: the priority pick;
	// group: every required host).
	poolIDs := make([]string, len(pool))
	for i, ph := range pool {
		poolIDs[i] = ph.id
	}
	res := slotsResult{
		Slots:      toSlotJSON(result.Free),
		Taken:      toSlotJSON(result.Taken),
		Hosts:      h.hostDisplayMap(ctx, poolIDs),
		ShowsTaken: showsTaken,
		Degraded:   degraded,
	}

	// Frequency caps (migration 00077): a slot in a window already at its cap
	// would only be rejected by Create, so drop it here rather than offering a
	// start that can't be taken. Per-member caps pass when at least one offered
	// host is still under the cap.
	if et.Limits.Any() {
		res.Slots, err = h.filterSlotsByLimits(ctx, et.ID, et.Limits, res.Slots, dateFrom, dateTo)
		if err != nil {
			return slotsResult{}, fmt.Errorf("frequency limits: %w", err)
		}
	}
	if want.NoticeGap {
		res.MinNoticeMinutes = et.MinNoticeMinutes
		res.MinNoticeDates = noticeDates(result.NoticeGap)
	}
	return res, nil
}

// limitActiveBookingPredicate mirrors the counting rule in booking.Service.Create:
// only bookings that would consume the event (not cancelled, not declined or
// expired approvals) count toward a frequency cap.
const limitActiveBookingPredicate = `b.status != 'cancelled'
	  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
	  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
	      SELECT 1 FROM event_types etx
	      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))`

// filterSlotsByLimits drops slots that fall in a frequency-capped window already
// at its limit (migration 00077). Counts are bucketed by the UTC window start
// each booking falls in — a slot in window W competes only with bookings that
// START inside W, matching the transactional check in Create. Per-member mode
// counts each host separately across ALL their event types: a slot survives if
// at least one offered host is still under the cap.
func (h *Handler) filterSlotsByLimits(ctx context.Context, eventTypeID string, l booking.FrequencyLimits, in []slotJSON, from, to time.Time) ([]slotJSON, error) {
	if len(in) == 0 || !l.Any() {
		return in, nil
	}
	// Bounds wide enough to hold every window a slot start could open.
	yearStart := time.Date(from.UTC().Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	yearEnd := time.Date(to.UTC().Year()+1, 1, 1, 0, 0, 0, 0, time.UTC)

	boundsFrom := yearStart.Format(time.RFC3339Nano)
	boundsTo := yearEnd.Format(time.RFC3339Nano)
	var rows *sql.Rows
	var err error
	if l.PerMember {
		rows, err = h.db.QueryContext(ctx, `
			SELECT b.start_at, bh.user_id FROM bookings b
			JOIN booking_hosts bh ON bh.booking_id = b.id
			WHERE bh.user_id IN (SELECT user_id FROM event_type_hosts WHERE event_type_id = ?)
			  AND `+limitActiveBookingPredicate+`
			  AND b.start_at >= ? AND b.start_at < ?`,
			eventTypeID, boundsFrom, boundsTo)
	} else {
		rows, err = h.db.QueryContext(ctx, `
			SELECT b.start_at, '' FROM bookings b
			WHERE b.event_type_id = ?
			  AND `+limitActiveBookingPredicate+`
			  AND b.start_at >= ? AND b.start_at < ?`,
			eventTypeID, boundsFrom, boundsTo)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type pastBooking struct {
		start time.Time
		host  string
	}
	var past []pastBooking
	for rows.Next() {
		var pb pastBooking
		var s string
		if err := rows.Scan(&s, &pb.host); err != nil {
			return nil, err
		}
		if pb.start, err = time.Parse(time.RFC3339Nano, s); err != nil {
			return nil, fmt.Errorf("parse booking start %q: %w", s, err)
		}
		past = append(past, pb)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := in[:0]
slotLoop:
	for _, sl := range in {
		start, err := time.Parse(time.RFC3339, sl.Start)
		if err != nil {
			out = append(out, sl) // keep an unparseable slot rather than drop it silently
			continue
		}
		for _, w := range l.Windows(start.UTC()) {
			if l.PerMember {
				// Count per host; slot survives when any offered host has room.
				hosts := sl.HostIDs
				if len(hosts) == 0 {
					continue // cannot attribute — leave the check to Create
				}
				anyFree := false
				for _, hostID := range hosts {
					n := 0
					for _, pb := range past {
						if pb.host == hostID && !pb.start.Before(w.Start) && pb.start.Before(w.End) {
							n++
						}
					}
					if n < w.Cap {
						anyFree = true
						break
					}
				}
				if !anyFree {
					continue slotLoop
				}
			} else {
				n := 0
				for _, pb := range past {
					if !pb.start.Before(w.Start) && pb.start.Before(w.End) {
						n++
					}
				}
				if n >= w.Cap {
					continue slotLoop
				}
			}
		}
		out = append(out, sl)
	}
	return out, nil
}

// noticeDates reduces the starts the minimum-notice rule withheld to the distinct days
// they fall on, ascending. The engine renders those starts in the booker's timezone, so
// formatting them here yields the same YYYY-MM-DD keys the booking surfaces group their
// slots by.
//
// A day is all a surface needs to explain the gap, and it is all that is sent: the
// individual withheld times would describe the host's working hours at a finer grain than
// the feature requires.
func noticeDates(gap []slots.Slot) []string {
	if len(gap) == 0 {
		return nil
	}
	out := make([]string, 0, 2) // the notice window spans a day or two at most
	seen := make(map[string]bool, 2)
	for _, s := range gap {
		day := s.Start.Format("2006-01-02")
		if seen[day] {
			continue
		}
		seen[day] = true
		out = append(out, day)
	}
	return out
}

// toSlotJSON renders engine slots for the wire. Taken slots carry no host ids, so
// host_ids is simply absent for them rather than invented.
func toSlotJSON(in []slots.Slot) []slotJSON {
	out := make([]slotJSON, len(in))
	for i, s := range in {
		out[i] = slotJSON{
			Start:   s.Start.Format(time.RFC3339),
			End:     s.End.Format(time.RFC3339),
			HostIDs: s.HostIDs,
		}
	}
	return out
}

// hostDisplayMap returns id → {name, avatar_url} for the given users, for rendering
// host faces on the public booking page.
func (h *Handler) hostDisplayMap(ctx context.Context, ids []string) map[string]map[string]string {
	out := map[string]map[string]string{}
	if len(ids) == 0 {
		return out
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rows, err := h.db.QueryContext(ctx,
		`SELECT id, name, COALESCE(avatar_url, '') FROM users WHERE id IN (`+strings.Join(ph, ",")+`)`, args...) // #nosec G202 -- ph is a fixed slice of literal "?" placeholders (one per id above); every value is bound via args..., never concatenated into the SQL text
	if err != nil {
		h.logger.ErrorContext(ctx, "slots: host display map", "error", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, avatar string
		if err := rows.Scan(&id, &name, &avatar); err != nil {
			continue
		}
		out[id] = map[string]string{"name": name, "avatar_url": avatar}
	}
	return out
}

// hostAvailability loads one host's timezone, availability rules, overrides, and
// busy intervals (DB bookings + Google Calendar free/busy) for the date range.
// loadHostSchedule loads a host's timezone plus the raw availability inputs (weekly
// rules + date overrides) that slots.ResolveDayWindows needs for eventTypeID. Shared by
// hostAvailability (slot generation, which layers busy-booking loading on top) and
// booking_handler.go's hostAvailableAt (booking-time validation), so the two can't
// drift. Returns materialized slices, closing each cursor before opening the next — the
// MaxOpenConns(1) pool can't hold two open cursors at once (see [[sqlite-single-connection]]).
func (h *Handler) loadHostSchedule(ctx context.Context, userID, eventTypeID string) (*time.Location, []slots.AvailabilityRule, []slots.AvailabilityOverride, error) {
	var hostTZName string
	if err := h.db.QueryRowContext(ctx,
		`SELECT iana_timezone FROM users WHERE id = ?`, userID).Scan(&hostTZName); err != nil {
		return nil, nil, nil, err
	}
	hostLoc, err := time.LoadLocation(hostTZName)
	if err != nil {
		hostLoc = time.UTC
	}

	ruleRows, err := h.db.QueryContext(ctx, `
		SELECT day_of_week, start_time, end_time
		FROM availability_rules
		WHERE user_id = ? AND (event_type_id = ? OR event_type_id IS NULL)
		ORDER BY day_of_week, start_time`, userID, eventTypeID)
	if err != nil {
		return nil, nil, nil, err
	}
	var rules []slots.AvailabilityRule
	for ruleRows.Next() {
		var dow int
		var start, end string
		if err := ruleRows.Scan(&dow, &start, &end); err != nil {
			ruleRows.Close() // #nosec G104 -- already returning the scan error; nothing more actionable
			return nil, nil, nil, err
		}
		rules = append(rules, slots.AvailabilityRule{DayOfWeek: time.Weekday(dow), StartTime: start, EndTime: end})
	}
	ruleRows.Close() // #nosec G104 -- rows already fully consumed above; nothing actionable on close error
	if err := ruleRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	ovRows, err := h.db.QueryContext(ctx, `
		SELECT date, is_available, COALESCE(start_time,''), COALESCE(end_time,'')
		FROM availability_overrides WHERE user_id = ?`, userID)
	if err != nil {
		return nil, nil, nil, err
	}
	var overrides []slots.AvailabilityOverride
	for ovRows.Next() {
		var dateStr string
		var isAvail int
		var startT, endT string
		if err := ovRows.Scan(&dateStr, &isAvail, &startT, &endT); err != nil {
			ovRows.Close() // #nosec G104 -- already returning the scan error; nothing more actionable
			return nil, nil, nil, err
		}
		date, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			continue
		}
		overrides = append(overrides, slots.AvailabilityOverride{Date: date, IsAvailable: isAvail != 0, StartTime: startT, EndTime: endT})
	}
	ovRows.Close() // #nosec G104 -- rows already fully consumed above; nothing actionable on close error
	if err := ovRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	return hostLoc, rules, overrides, nil
}

func (h *Handler) hostAvailability(ctx context.Context, userID, eventTypeID string, dateFrom, dateTo time.Time) (slots.HostAvailability, bool, error) {
	hostLoc, rules, overrides, err := h.loadHostSchedule(ctx, userID, eventTypeID)
	if err != nil {
		return slots.HostAvailability{}, false, err
	}

	// Widen the busy window by a day on each side. Slots are generated for
	// host-local days, but bookings are stored in UTC — a morning slot for a
	// positive-UTC-offset host (e.g. NZ) maps to the *previous* UTC day, so a
	// tight [dateFrom, dateTo] UTC window would miss the booking that blocks it
	// and the slot would be wrongly offered (then 409 at booking time).
	// Over-fetching is harmless: the engine only subtracts busy that overlaps.
	busyFrom := dateFrom.Add(-24 * time.Hour).Format(time.RFC3339)
	busyTo := dateTo.Add(48 * time.Hour).Format(time.RFC3339)
	// Count every booking this host attends (primary OR a Group/fixed-host seat) as
	// busy — join booking_hosts rather than matching bookings.host_id, so a host on
	// a multi-host call isn't offered an overlapping slot on another event.
	busyRows, err := h.db.QueryContext(ctx, `
		SELECT b.start_at, b.end_at FROM bookings b
		JOIN booking_hosts bh ON bh.booking_id = b.id
		WHERE bh.user_id = ? AND b.status != 'cancelled'
		  -- Approval holds (migration 00074): declined/expired never block a slot;
		  -- pending blocks only while the event type's pending_blocks_slot is on.
		  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
		  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
		      SELECT 1 FROM event_types etx
		      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
		  AND b.start_at >= ? AND b.start_at < ?`,
		userID, busyFrom, busyTo)
	if err != nil {
		return slots.HostAvailability{}, false, err
	}
	defer busyRows.Close()
	var busy []slots.Interval
	for busyRows.Next() {
		var startStr, endStr string
		if err := busyRows.Scan(&startStr, &endStr); err != nil {
			return slots.HostAvailability{}, false, err
		}
		s, err1 := time.Parse(time.RFC3339Nano, startStr)
		e, err2 := time.Parse(time.RFC3339Nano, endStr)
		if err1 != nil || err2 != nil {
			continue
		}
		busy = append(busy, slots.Interval{Start: s, End: e})
	}
	if err := busyRows.Err(); err != nil {
		return slots.HostAvailability{}, false, err
	}

	// Calnode's own events on this host's calendar also show up in Google free/busy,
	// but the DB query above is the source of truth for them (§6.2) — so subtract
	// them from the free/busy result. This removes the double-count for confirmed
	// bookings and, crucially, stops a *cancelled* booking whose Google event hasn't
	// been deleted yet from blocking the freed slot. external_event_id is non-empty
	// only while we believe a Google event still exists (it's cleared on a successful
	// cancel, inline or via the reconciler), so this targets exactly our own events.
	// Materialise fully before the free/busy call (single-connection pool).
	ownEvents, err := h.ownCalendarEvents(ctx, userID, busyFrom, busyTo)
	if err != nil {
		return slots.HostAvailability{}, false, err
	}

	// Merge Google Calendar free/busy (check_conflicts connections only), minus our
	// own events. A provider outage must not silently read as free time: mark the
	// computation degraded so surfaces can warn (booking itself stays fail-closed
	// and rejects these slots at commit time).
	degraded := false
	if gc := h.getCal(); gc != nil {
		if gcalBusy, err := gc.FreeBusy(ctx, userID, dateFrom, dateTo.Add(24*time.Hour)); err != nil {
			h.logger.ErrorContext(ctx, "slots: gcal freebusy", "error", err, "host", userID)
			degraded = true
		} else {
			busy = append(busy, slots.SubtractIntervals(gcalBusy, ownEvents)...)
		}
	}

	return slots.HostAvailability{HostID: userID, Location: hostLoc, Rules: rules, Overrides: overrides, Busy: busy}, degraded, nil
}

func (h *Handler) ownCalendarEvents(ctx context.Context, userID, from, to string) ([]slots.Interval, error) {
	rows, err := h.db.QueryContext(ctx, `
		SELECT b.start_at, b.end_at FROM bookings b
		JOIN booking_hosts bh ON bh.booking_id = b.id
		WHERE bh.user_id = ? AND COALESCE(bh.external_event_id, '') != ''
		  AND b.start_at < ? AND b.end_at > ?`, userID, to, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []slots.Interval
	for rows.Next() {
		var startStr, endStr string
		if err := rows.Scan(&startStr, &endStr); err != nil {
			return nil, err
		}
		start, startErr := time.Parse(time.RFC3339Nano, startStr)
		end, endErr := time.Parse(time.RFC3339Nano, endStr)
		if startErr != nil || endErr != nil {
			continue
		}
		events = append(events, slots.Interval{Start: start, End: end})
	}
	return events, rows.Err()
}

// parseDateRangeStr resolves from/to date strings (either may be "") to UTC-midnight times.
// Returns (from, to, ok). ok=false means the params were malformed.
// maxFutureDays=0 is treated as 365 (no configured limit). The resolved
// cap is always enforced on to= and past from= dates are moved to today.
// A hard 366-day ceiling bounds work even for oversized max_future_days settings;
// smaller configured horizons (and the existing 365-day default) still apply.
func parseDateRangeStr(fromStr, toStr string, now time.Time, maxFutureDays int) (time.Time, time.Time, bool) {
	today := now.UTC().Truncate(24 * time.Hour)

	// Mirror generate.go: 0 means "no configured limit"; use 365 as the cap.
	effectiveMax := maxFutureDays
	if effectiveMax <= 0 {
		effectiveMax = 365
	}
	const maxRangeDays = 366
	if effectiveMax > maxRangeDays {
		effectiveMax = maxRangeDays
	}
	cap := today.AddDate(0, 0, effectiveMax)

	var dateFrom, dateTo time.Time
	var err error

	if fromStr == "" {
		dateFrom = today
	} else {
		dateFrom, err = time.Parse("2006-01-02", fromStr)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
	}
	if dateFrom.Before(today) {
		dateFrom = today
	}
	if toStr == "" {
		dateTo = cap
	} else {
		dateTo, err = time.Parse("2006-01-02", toStr)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		// Clamp caller-supplied to= against the cap to prevent DoS.
		if dateTo.After(cap) {
			dateTo = cap
		}
	}
	if dateTo.Before(dateFrom) {
		return time.Time{}, time.Time{}, false
	}
	return dateFrom, dateTo, true
}

// resourceBusyIntervals returns the windows in which the event type's ENTIRE
// linked resource pool is exhausted (migration 00076) — i.e. no linked resource
// could take another booking. A single resource's "full" windows come from a
// sweep over its consumed intervals (count >= capacity); the pool's answer is
// the intersection of every resource's full windows, because the pool is only
// exhausted when all of its resources are. An event type with no resources gets
// nil — nothing added.
func (h *Handler) resourceBusyIntervals(ctx context.Context, etID string, from, to time.Time) ([]slots.Interval, error) {
	resRows, err := h.db.QueryContext(ctx, `
		SELECT r.id, r.capacity
		FROM event_type_resources etr JOIN resources r ON r.id = etr.resource_id
		WHERE etr.event_type_id = ?`, etID)
	if err != nil {
		return nil, err
	}
	type resCap struct {
		id       string
		capacity int
	}
	var pool []resCap
	for resRows.Next() {
		var r resCap
		if err := resRows.Scan(&r.id, &r.capacity); err != nil {
			resRows.Close() // #nosec G104
			return nil, err
		}
		pool = append(pool, r)
	}
	resRows.Close() // #nosec G104 -- fully consumed
	if len(pool) == 0 {
		return nil, nil
	}

	fromStr, toStr := from.UTC().Format(time.RFC3339Nano), to.UTC().Format(time.RFC3339Nano)
	var exhausted []slots.Interval
	for i, r := range pool {
		bkRows, err := h.db.QueryContext(ctx, `
			SELECT b.start_at, b.end_at FROM booking_resources br
			JOIN bookings b ON b.id = br.booking_id
			WHERE br.resource_id = ? AND b.status != 'cancelled'
			  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
			  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
			      SELECT 1 FROM event_types etx
			      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
			  AND b.start_at < ? AND b.end_at > ?`,
			r.id, toStr, fromStr)
		if err != nil {
			return nil, err
		}
		var ivs []slots.Interval
		for bkRows.Next() {
			var sStr, eStr string
			if err := bkRows.Scan(&sStr, &eStr); err != nil {
				bkRows.Close() // #nosec G104
				return nil, err
			}
			s, err1 := time.Parse(time.RFC3339Nano, sStr)
			e, err2 := time.Parse(time.RFC3339Nano, eStr)
			if err1 != nil || err2 != nil {
				continue
			}
			ivs = append(ivs, slots.Interval{Start: s, End: e})
		}
		bkRows.Close() // #nosec G104 -- fully consumed

		full := capacityFullIntervals(ivs, r.capacity)
		if i == 0 {
			exhausted = full
		} else {
			exhausted = intersectIntervals(exhausted, full)
		}
		if len(exhausted) == 0 {
			return nil, nil // pool can never be exhausted in range
		}
	}
	return exhausted, nil
}

// capacityFullIntervals sweeps a resource's consumed intervals and returns the
// windows where at least `capacity` of them overlap — the times the resource is
// fully committed.
func capacityFullIntervals(ivs []slots.Interval, capacity int) []slots.Interval {
	type ev struct {
		t     time.Time
		delta int
	}
	var evs []ev
	for _, iv := range ivs {
		if iv.IsEmpty() {
			continue
		}
		evs = append(evs, ev{iv.Start, 1}, ev{iv.End, -1})
	}
	if len(evs) == 0 {
		return nil
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].t.Equal(evs[j].t) {
			return evs[i].delta < evs[j].delta // close before open at same instant
		}
		return evs[i].t.Before(evs[j].t)
	})
	var out []slots.Interval
	count, openStart := 0, time.Time{}
	for _, e := range evs {
		if e.delta < 0 {
			if count >= capacity {
				out = append(out, slots.Interval{Start: openStart, End: e.t})
			}
		}
		count += e.delta
		if e.delta > 0 && count == capacity {
			openStart = e.t
		}
	}
	return out
}

// intersectIntervals returns the overlap of two interval lists (both already
// non-overlapping within themselves or not — output is normalised).
func intersectIntervals(a, b []slots.Interval) []slots.Interval {
	sort.Slice(a, func(i, j int) bool { return a[i].Start.Before(a[j].Start) })
	sort.Slice(b, func(i, j int) bool { return b[i].Start.Before(b[j].Start) })
	var out []slots.Interval
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		s := a[i].Start
		if b[j].Start.After(s) {
			s = b[j].Start
		}
		e := a[i].End
		if b[j].End.Before(e) {
			e = b[j].End
		}
		if s.Before(e) {
			out = append(out, slots.Interval{Start: s, End: e})
		}
		if a[i].End.Before(b[j].End) {
			i++
		} else {
			j++
		}
	}
	return out
}
