package handler

// Tác giả: Devin (Devin) · Cập nhật: 2026-11-30

import (
	"net/http"
	"sync"
	"time"
)

// emailSendLimiter is a per-handler, process-local backstop to the server's IP
// limiter. Unlike the booking throttle (which counts durable booking rows), it
// counts attempts, including unknown/disabled accounts, before any lookup so the
// response cannot disclose membership. Both rolling limits are checked atomically.
// The server's keyed rateLimiter is package-private and cannot be imported here
// (server already imports handler). The zero value is ready for use.
type emailSendLimiter struct {
	mu          sync.Mutex
	sends       map[string][]time.Time
	nextCleanup time.Time
}

func (l *emailSendLimiter) allow(kind, email string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sends == nil {
		l.sends = make(map[string][]time.Time)
	}
	if !now.Before(l.nextCleanup) {
		for key, times := range l.sends {
			if !times[len(times)-1].After(now.Add(-time.Hour)) {
				delete(l.sends, key)
			}
		}
		l.nextCleanup = now.Add(time.Minute)
	}
	key := kind + "|" + email
	times := l.sends[key]
	for len(times) > 0 && !times[0].After(now.Add(-time.Hour)) {
		times = times[1:]
	}
	minuteCount := 0
	for _, sent := range times {
		if sent.After(now.Add(-time.Minute)) {
			minuteCount++
		}
	}
	if minuteCount >= 3 || len(times) >= 10 {
		return false
	}
	// Bound memory even when distributed clients submit arbitrary destinations.
	// Fail closed rather than evicting an active destination and resetting its cap.
	if len(times) == 0 && len(l.sends) >= 10000 {
		return false
	}
	l.sends[key] = append(times, now)
	return true
}

func (h *Handler) allowEmailSend(w http.ResponseWriter, kind, email string) bool {
	if h.emailSends.allow(kind, email, time.Now()) {
		return true
	}
	// Fixed English matches the admin auth endpoints and existing IP limiter.
	// err_email_throttled is booking-specific (and absent from the admin catalog).
	w.Header().Set("Retry-After", "60")
	h.writeError(w, http.StatusTooManyRequests, "Too many email requests. Please try again later.")
	return false
}
