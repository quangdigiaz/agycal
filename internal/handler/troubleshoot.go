package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/calnode/calnode/internal/booking"
	"github.com/calnode/calnode/internal/slots"
)

// Troubleshoot availability: answers "why is this day empty/thin?" for an
// event type, broken down by cause — weekly rules, date overrides, busy
// bookings, external-calendar busy, exhausted resources, frequency caps and
// the minimum-notice window. Visible to anyone who can see the event type
// (owner, assigned host, admin) plus watchers (migration 00078) — the
// receptionist watching an event type is exactly who needs this answer.
//
// GET /v1/event-types/{slug}/troubleshoot?date=YYYY-MM-DD&tz=IANA
func (h *Handler) TroubleshootSlots(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	slug := r.PathValue("slug")
	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		h.writeError(w, http.StatusBadRequest, "date is required (YYYY-MM-DD)")
		return
	}
	day, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}
	tzName := r.URL.Query().Get("tz")
	if tzName == "" {
		tzName = "UTC"
	}
	bookerTZ, err := time.LoadLocation(tzName)
	if err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid tz: "+tzName)
		return
	}

	// Same read scope as GetEventType, widened to watchers.
	row := h.db.QueryRowContext(r.Context(), "SELECT "+etColumns+etOwnerColumns+`
FROM event_types
WHERE slug = ? AND (? = 1 OR user_id = ?
   OR id IN (SELECT event_type_id FROM event_type_hosts WHERE user_id = ?)
   OR id IN (SELECT event_type_id FROM event_type_watchers WHERE user_id = ?))`,
		slug, boolArg(user.IsAdmin), user.ID, user.ID, user.ID)
	et, err := scanEventTypeWithOwner(row, user)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "troubleshoot: load event type", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if et == nil {
		h.writeError(w, http.StatusNotFound, "event type not found")
		return
	}

	hosts, err := h.resolveEventTypeHosts(r.Context(), et.ID)
	if err != nil {
		h.logger.ErrorContext(r.Context(), "troubleshoot: resolve hosts", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	// The pool that gates slots, mirroring computeSlots: round-robin takes
	// required+rotation; fixed/collective gate on required only.
	var pool []EventHost
	for _, hh := range hosts {
		if et.RoutingMode == "round_robin" {
			if hh.Role == "rotation" || hh.Role == "required" {
				pool = append(pool, hh)
			}
		} else if hh.Role == "required" {
			pool = append(pool, hh)
		}
	}

	// Busy range: the requested day is host-local, bookings are UTC — widen a
	// day each side like hostAvailability does.
	busyFrom := day.Add(-24 * time.Hour).Format(time.RFC3339)
	busyTo := day.Add(48 * time.Hour).Format(time.RFC3339)

	type ivJSON struct {
		Start  string `json:"start"`
		End    string `json:"end"`
		Source string `json:"source,omitempty"`
	}
	toIV := func(iv slots.Interval, source string) ivJSON {
		return ivJSON{Start: iv.Start.UTC().Format(time.RFC3339), End: iv.End.UTC().Format(time.RFC3339), Source: source}
	}

	// Resource-pool exhaustion applies to every host equally — the engine adds
	// it to each host's busy; the diagnosis lists it once, at top level.
	var resBusy []ivJSON
	resIVs, err := h.resourceBusyIntervals(r.Context(), et.ID, day, day.Add(48*time.Hour))
	if err != nil {
		h.logger.ErrorContext(r.Context(), "troubleshoot: resource busy", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	for _, iv := range resIVs {
		resBusy = append(resBusy, toIV(iv, "resource"))
	}

	type hostDiag struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Role        string   `json:"role"`
		Timezone    string   `json:"timezone"`
		WeeklyRules []string `json:"weekly_rules"`
		Override    any      `json:"override"`
		WorkWindows []ivJSON `json:"work_windows"`
		Busy        []ivJSON `json:"busy"`
		Degraded    bool     `json:"degraded,omitempty"`
	}
	outHosts := make([]hostDiag, 0, len(pool))
	for _, ph := range pool {
		hd := hostDiag{ID: ph.UserID, Role: ph.Role, WeeklyRules: []string{}, WorkWindows: []ivJSON{}, Busy: []ivJSON{}}
		if err := h.db.QueryRowContext(r.Context(),
			`SELECT name FROM users WHERE id = ?`, ph.UserID).Scan(&hd.Name); err != nil {
			hd.Name = ph.UserID
		}

		// Event-type management is not consent to disclose another host's
		// private calendar. Instance owners are admins; only admins or the
		// host themselves may inspect sensitive per-host diagnostics.
		if !user.IsAdmin && ph.UserID != user.ID {
			outHosts = append(outHosts, hd)
			continue
		}

		hostLoc, rules, overrides, err := h.loadHostSchedule(r.Context(), ph.UserID, et.ID)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "troubleshoot: host schedule", "error", err, "host", ph.UserID)
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		hd.Timezone = hostLoc.String()
		localDay := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, hostLoc)
		for _, ru := range rules {
			if ru.DayOfWeek == localDay.Weekday() {
				hd.WeeklyRules = append(hd.WeeklyRules, ru.StartTime+"–"+ru.EndTime)
			}
		}
		for _, ov := range overrides {
			if ov.Date.Year() == day.Year() && ov.Date.YearDay() == day.YearDay() {
				hd.Override = map[string]any{
					"is_available": ov.IsAvailable,
					"start":        ov.StartTime,
					"end":          ov.EndTime,
				}
			}
		}
		wins, err := slots.ResolveDayWindows(hostLoc, localDay, rules, overrides)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "troubleshoot: day windows", "error", err, "host", ph.UserID)
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		for _, w := range wins {
			hd.WorkWindows = append(hd.WorkWindows, toIV(w, ""))
		}

		// Bookings busy — same predicate as hostAvailability.
		bkRows, err := h.db.QueryContext(r.Context(), `
			SELECT b.start_at, b.end_at FROM bookings b
			JOIN booking_hosts bh ON bh.booking_id = b.id
			WHERE bh.user_id = ? AND b.status != 'cancelled'
			  AND COALESCE(b.approval_state, 'none') NOT IN ('declined', 'expired')
			  AND (COALESCE(b.approval_state, 'none') != 'pending' OR EXISTS (
			      SELECT 1 FROM event_types etx
			      WHERE etx.id = b.event_type_id AND etx.pending_blocks_slot = 1))
			  AND b.start_at >= ? AND b.start_at < ?`,
			ph.UserID, busyFrom, busyTo)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "troubleshoot: bookings busy", "error", err)
			h.writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		for bkRows.Next() {
			var sStr, eStr string
			if err := bkRows.Scan(&sStr, &eStr); err != nil {
				bkRows.Close()
				h.writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			s, err1 := time.Parse(time.RFC3339Nano, sStr)
			e, err2 := time.Parse(time.RFC3339Nano, eStr)
			if err1 == nil && err2 == nil {
				hd.Busy = append(hd.Busy, toIV(slots.Interval{Start: s, End: e}, "booking"))
			}
		}
		bkRows.Close()

		// External-calendar busy — same subtraction of our own events as
		// hostAvailability, so the diagnosis matches what the engine sees.
		if gc := h.getCal(); gc != nil {
			ownEvents, err := h.ownCalendarEvents(r.Context(), ph.UserID, busyFrom, busyTo)
			if err != nil {
				h.logger.ErrorContext(r.Context(), "troubleshoot: own events", "error", err)
				h.writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if gcalBusy, err := gc.FreeBusy(r.Context(), ph.UserID, day, day.Add(48*time.Hour)); err != nil {
				hd.Degraded = true
			} else {
				for _, iv := range slots.SubtractIntervals(gcalBusy, ownEvents) {
					hd.Busy = append(hd.Busy, toIV(iv, "calendar"))
				}
			}
		}
		for _, iv := range resIVs {
			hd.Busy = append(hd.Busy, toIV(iv, "resource"))
		}
		outHosts = append(outHosts, hd)
	}

	// Frequency caps: how full each window containing this date already is.
	limits := booking.FrequencyLimits{
		PerDay: et.LimitPerDay, PerWeek: et.LimitPerWeek,
		PerMonth: et.LimitPerMonth, PerYear: et.LimitPerYear, PerMember: et.LimitPerMember,
	}
	var outLimits []map[string]any
	if limits.Any() {
		noonUTC := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.UTC)
		wins := limits.Windows(noonUTC)
		// Windows() emits only non-zero caps in day→year order; the window's
		// span identifies the name unambiguously (caps may repeat across fields).
		nameFor := func(w booking.CappedWindow) string {
			switch d := w.End.Sub(w.Start); {
			case d == 24*time.Hour:
				return "day"
			case d == 7*24*time.Hour:
				return "week"
			case d < 300*24*time.Hour:
				return "month"
			default:
				return "year"
			}
		}
		for _, w := range wins {
			entry := map[string]any{"window": nameFor(w), "cap": w.Cap,
				"start": w.Start.Format(time.RFC3339), "end": w.End.Format(time.RFC3339)}
			if limits.PerMember {
				used := map[string]int{}
				for _, ph := range pool {
					// Counts span all event types and are private host data too.
					if !user.IsAdmin && ph.UserID != user.ID {
						continue
					}
					var n int
					if err := h.db.QueryRowContext(r.Context(), `
						SELECT COUNT(*) FROM bookings b
						JOIN booking_hosts bh ON bh.booking_id = b.id
						WHERE bh.user_id = ? AND `+limitActiveBookingPredicate+`
						  AND b.start_at >= ? AND b.start_at < ?`,
						ph.UserID, w.Start.Format(time.RFC3339Nano), w.End.Format(time.RFC3339Nano)).Scan(&n); err == nil {
						used[ph.UserID] = n
					}
				}
				entry["used_per_host"] = used
			} else {
				var n int
				if err := h.db.QueryRowContext(r.Context(), `
					SELECT COUNT(*) FROM bookings b
					WHERE b.event_type_id = ? AND `+limitActiveBookingPredicate+`
					  AND b.start_at >= ? AND b.start_at < ?`,
					et.ID, w.Start.Format(time.RFC3339Nano), w.End.Format(time.RFC3339Nano)).Scan(&n); err == nil {
					entry["used"] = n
				}
			}
			outLimits = append(outLimits, entry)
		}
	}

	// Actual bookable slots for the day, through the shared computation so the
	// diagnosis ends on the same answer the booking page gives. An inactive or
	// private event type yields no slots rather than an error — the breakdown
	// above still explains why.
	slotOut := []slotJSON{}
	if res, err := h.computeSlots(r.Context(), slug, tzName, dateStr, dateStr, slotsWanted{}); err == nil {
		slotOut = res.Slots
	} else if !errors.Is(err, errEventTypeNotFound) && !errors.Is(err, errBadDateRange) && !errors.Is(err, errInvalidTimezone) {
		h.logger.ErrorContext(r.Context(), "troubleshoot: slots", "error", err)
		h.writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// Min notice: whether this whole day (in the requested tz) sits below the
	// policy's cutoff — an entire day before the cutoff explains a fully empty
	// result even when every host has wide-open rules.
	now := time.Now().UTC()
	dayEnd := time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, bookerTZ)
	blocksDate := et.MinNoticeMinutes > 0 &&
		dayEnd.UTC().Before(now.Add(time.Duration(et.MinNoticeMinutes)*time.Minute))

	body := map[string]any{
		"date":       dateStr,
		"event_type": et,
		"hosts":      outHosts,
		"slots":      slotOut,
		"min_notice": map[string]any{"minutes": et.MinNoticeMinutes, "blocks_date": blocksDate},
	}
	if len(resBusy) > 0 {
		body["resource_busy"] = resBusy
	}
	if len(outLimits) > 0 {
		body["limits"] = outLimits
	}
	h.writeJSON(w, http.StatusOK, body)
}
