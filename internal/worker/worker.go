package worker

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/calnode/calnode/internal/branding"
	"github.com/calnode/calnode/internal/i18n"
	"github.com/calnode/calnode/internal/mailer"
	"github.com/calnode/calnode/internal/netutil"
	"github.com/calnode/calnode/internal/secret"
	"github.com/calnode/calnode/internal/sms"
	"github.com/calnode/calnode/internal/uid"
	"github.com/calnode/calnode/internal/webhook"
)

// webhookDeliveryRetention is how long a finished webhook delivery is kept before the
// purge sweeps it. Long enough to still be useful when someone investigates a failure
// days later, short enough that the table cannot grow without bound. The deliveries UI
// only ever shows the 50 most recent, so this is not what limits what anyone can see.
const webhookDeliveryRetention = 30 * 24 * time.Hour

// Worker polls the jobs table and processes pending jobs (webhooks, reminders).
type Worker struct {
	db                  *sql.DB
	svc                 *webhook.Service
	mailer              mailer.Mailer
	logger              *slog.Logger
	httpClient          *http.Client
	publicURL           string                                         // booker-facing base URL for outbound email links/assets
	handlers            map[string]func(context.Context, string) error // custom job types (e.g. notetaker)
	webhookAllowedCIDRs []*net.IPNet                                   // WEBHOOK_ALLOWED_CIDRS — also passed to the SMS webhook sender
	encKey              [32]byte                                       // decrypts server_settings *_enc secrets (e.g. sms_twilio_token_enc)
	encKeySet           bool                                           // WithEncKey was called — gates the boot-time SMS token sweep
	done                chan struct{}
}

// RegisterHandler registers a processor for a custom job type whose logic lives outside this
// package (e.g. the notetaker jobs in the handler package, which need LLM/S3/encKey). Call before
// Run; processJob falls back to these for any type it doesn't handle natively.
func (w *Worker) RegisterHandler(typ string, fn func(context.Context, string) error) {
	w.handlers[typ] = fn
}

// WithHTTPClient overrides the default SSRF-safe HTTP client. Intended for testing only.
func WithHTTPClient(c *http.Client) func(*Worker) {
	return func(w *Worker) { w.httpClient = c }
}

// WithWebhookAllowedCIDRs lets webhook delivery reach these private networks
// (WEBHOOK_ALLOWED_CIDRS). The dial-time guard stays on for everything else; see
// netutil.SafeTransportAllowing.
func WithWebhookAllowedCIDRs(allowed []*net.IPNet) func(*Worker) {
	return func(w *Worker) {
		w.webhookAllowedCIDRs = allowed
		if len(allowed) > 0 {
			// A new client rather than a mutated one, so a client handed in through
			// WithHTTPClient is never altered behind its owner's back.
			w.httpClient = &http.Client{
				Timeout:   w.httpClient.Timeout,
				Transport: netutil.SafeTransportAllowing(w.logger, "worker: webhook SSRF block", allowed),
			}
		}
	}
}

// WithEncKey sets the AES-256 key used to decrypt server_settings *_enc
// columns (e.g. sms_twilio_token_enc). A zero key matches secret.ParseKey("")
// — fine for dev/test, where encryption is effectively keyed by zero too.
func WithEncKey(key [32]byte) func(*Worker) {
	return func(w *Worker) { w.encKey, w.encKeySet = key, true }
}

// WithMailer configures the mailer used to send reminder emails.
func WithMailer(m mailer.Mailer) func(*Worker) {
	return func(w *Worker) { w.mailer = m }
}

// WithPublicURL sets the booker-facing base URL used to turn stored relative
// branding asset paths into absolute URLs in outbound email. Callers pass the
// same value handler.publicURL() resolves (PUBLIC_BASE_URL, falling back to the
// identity base URL).
func WithPublicURL(url string) func(*Worker) {
	return func(w *Worker) { w.publicURL = url }
}

func New(db *sql.DB, svc *webhook.Service, logger *slog.Logger, opts ...func(*Worker)) *Worker {
	w := &Worker{
		db:       db,
		svc:      svc,
		mailer:   &mailer.Noop{},
		logger:   logger,
		handlers: map[string]func(context.Context, string) error{},
		httpClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: netutil.SafeTransport(logger, "worker: webhook SSRF block"),
		},
		done: make(chan struct{}),
	}
	for _, o := range opts {
		o(w)
	}
	w.sweepLegacySMSTokens(context.Background())
	return w
}

// sweepLegacySMSTokens eagerly runs the lazy sms_twilio_token →
// sms_twilio_token_enc migration (see loadSMSConfig) over every server_settings
// row once at startup. Without it an install that stores a token but never
// sends an SMS keeps the cleartext — and every Litestream backup carries it —
// indefinitely. Migration 00085 blanks rows whose _enc is already populated;
// this sweep handles the rows still waiting for their first job.
//
// Fail closed: without an encryption key the plaintext is left alone (and
// loadSMSConfig's lazy path stays the only migrator), because writing an
// unkeyed "encryption" would be worse than no sweep.
func (w *Worker) sweepLegacySMSTokens(ctx context.Context) {
	rows, err := w.db.QueryContext(ctx, `
		SELECT id, sms_twilio_token, sms_twilio_token_enc
		FROM server_settings
		WHERE sms_twilio_token != ''`)
	if err != nil {
		w.logger.WarnContext(ctx, "worker: sms token sweep: query", "error", err)
		return
	}
	type row struct {
		id, legacy, enc string
	}
	var pending []row
	for rows.Next() {
		var r row
		var id int64
		if err := rows.Scan(&id, &r.legacy, &r.enc); err != nil {
			w.logger.WarnContext(ctx, "worker: sms token sweep: scan", "error", err)
			continue
		}
		r.id = fmt.Sprintf("%d", id)
		pending = append(pending, r)
	}
	rows.Close() // #nosec G104 -- fully consumed

	for _, r := range pending {
		if r.enc != "" {
			// Encryption already happened (lazy path or a settings save);
			// only the plaintext column still needs blanking — no key needed.
			if _, err := w.db.ExecContext(ctx,
				`UPDATE server_settings SET sms_twilio_token = '' WHERE id = ?`, r.id); err != nil {
				w.logger.WarnContext(ctx, "worker: sms token sweep: blank plaintext", "error", err)
			}
			continue
		}
		if !w.encKeySet {
			w.logger.WarnContext(ctx,
				"worker: sms token sweep: plaintext twilio token present but no encryption key configured; leaving legacy column untouched")
			continue
		}
		enc, err := secret.Encrypt(w.encKey, r.legacy)
		if err != nil {
			w.logger.WarnContext(ctx, "worker: sms token sweep: encrypt", "error", err)
			continue
		}
		// Conditional on the plaintext still matching what we read, so a
		// concurrent settings save is never clobbered.
		if _, err := w.db.ExecContext(ctx, `
			UPDATE server_settings
			SET sms_twilio_token_enc = ?, sms_twilio_token = ''
			WHERE id = ? AND sms_twilio_token = ?`, enc, r.id, r.legacy); err != nil {
			w.logger.WarnContext(ctx, "worker: sms token sweep: update", "error", err)
		}
	}
}

// Run polls for pending jobs every 5 seconds until ctx is cancelled.
// When ctx is cancelled the current Poll cycle (if any) runs to completion
// before Run returns, so in-progress jobs are not abandoned mid-delivery.
// Call Wait to block until Run has exited.
func (w *Worker) Run(ctx context.Context) {
	defer close(w.done)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Poll uses a background context so that a shutdown signal does not
			// cancel an in-progress webhook delivery or reminder email mid-flight.
			w.Poll(context.Background())
		}
	}
}

// Wait blocks until Run has returned. It returns immediately if Run was never
// started or has already exited.
func (w *Worker) Wait() {
	<-w.done
}

// Poll processes one batch of pending jobs. Exported for testing.
func (w *Worker) Poll(ctx context.Context) {
	now := time.Now().UTC().Format(time.RFC3339)

	// Purge expired manage tokens and sessions to keep tables small.
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM booking_manage_tokens WHERE expires_at < ?`, now); err != nil {
		w.logger.Error("worker: purge expired tokens", "error", err)
	}
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE expires_at < ?`, now); err != nil {
		w.logger.Error("worker: purge expired sessions", "error", err)
	}
	// Magic-link tokens are single-use + short-lived; sweep expired/consumed ones.
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM magic_link_tokens WHERE expires_at < ? OR used_at IS NOT NULL`, now); err != nil {
		w.logger.Error("worker: purge magic link tokens", "error", err)
	}
	// Idempotency keys are only useful for the retry window of the original
	// request; purge them 24h after creation so the table stays small.
	idemCutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM idempotency_keys WHERE created_at < ?`, idemCutoff); err != nil {
		w.logger.Error("worker: purge idempotency keys", "error", err)
	}
	// Expired MCP OAuth authorization codes are single-use and short-lived; sweep the
	// abandoned ones so the table doesn't accumulate dead rows.
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM oauth_auth_codes WHERE expires_at < ?`, now); err != nil {
		w.logger.Error("worker: purge oauth auth codes", "error", err)
	}
	// Webhook deliveries are a log: the UI shows the 50 most recent and nothing reads
	// them back for state. Nothing purged them, so on a busy instance they accumulated
	// for its entire life, inside the SQLite file Litestream replicates offsite.
	//
	// Only terminal rows are swept, and only ones with a recorded attempt time. A
	// pending delivery still has a jobs row pointing at it by id, and deleting one out
	// from under its job would turn a deliverable webhook into a permanent failure.
	// Reaching 'success' or 'failed' means the job already ran to completion.
	deliveryCutoff := time.Now().UTC().Add(-webhookDeliveryRetention).Format(time.RFC3339)
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM webhook_deliveries
		 WHERE status IN ('success', 'failed')
		   AND last_attempted_at IS NOT NULL
		   AND last_attempted_at < ?`, deliveryCutoff); err != nil {
		w.logger.Error("worker: purge webhook deliveries", "error", err)
	}
	// Purge terminal jobs older than 30 days. Every booking creates webhook +
	// reminder rows; without this the table (and its Litestream-replicated copy)
	// grows for the life of the instance. finished_at is set on every
	// done/failed transition below, so only completed work is swept.
	jobCutoff := time.Now().UTC().Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := w.db.ExecContext(ctx,
		`DELETE FROM jobs WHERE status IN ('done', 'failed') AND finished_at IS NOT NULL AND finished_at < ?`, jobCutoff); err != nil {
		w.logger.Error("worker: purge old jobs", "error", err)
	}
	// Backstop for the Stripe checkout.session.expired webhook: release any payment hold
	// still pending well past the 31-min checkout window, freeing the slot. The webhook
	// normally does this promptly; this catches missed/late deliveries.
	holdCutoff := time.Now().UTC().Add(-45 * time.Minute).Format(time.RFC3339)
	if _, err := w.db.ExecContext(ctx,
		`UPDATE bookings SET status = 'cancelled', cancellation_reason = 'payment not completed'
		 WHERE status = 'confirmed' AND payment_status = 'pending' AND created_at < ?`, holdCutoff); err != nil {
		w.logger.Error("worker: release expired payment holds", "error", err)
	}
	// Approval-request expiry (migration 00074): pending requests older than the
	// event type's request_expiry_minutes auto-decline, releasing any held slot.
	w.expirePendingRequests(ctx, time.Now().UTC())

	// Reaper: handle running jobs whose lock has expired (process crashed mid-job).
	// Jobs with retries remaining are reset to pending with a 1-minute delay so
	// they do not immediately re-enter this Poll cycle. Jobs that have already
	// exhausted max_attempts are marked failed directly.
	reaperRunAt := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	if _, err := w.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'pending', run_at = ?, last_error = 'recovered after crash'
		WHERE status = 'running' AND locked_until < ? AND attempts < max_attempts`,
		reaperRunAt, now); err != nil {
		w.logger.Error("worker: reaper: reset", "error", err)
	}
	if _, err := w.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'failed', last_error = 'max attempts exceeded after crash', finished_at = ?
		WHERE status = 'running' AND locked_until < ? AND attempts >= max_attempts`, now, now); err != nil {
		w.logger.Error("worker: reaper: fail exhausted", "error", err)
	}

	rows, err := w.db.QueryContext(ctx, `
		SELECT id, type, payload, attempts, max_attempts
		FROM jobs
		WHERE status = 'pending' AND run_at <= ?
		ORDER BY run_at ASC, id ASC
		LIMIT 10`, now)
	if err != nil {
		w.logger.Error("worker: poll", "error", err)
		return
	}

	type job struct {
		id, typ, payload      string
		attempts, maxAttempts int
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.typ, &j.payload, &j.attempts, &j.maxAttempts); err != nil {
			w.logger.Error("worker: scan job", "error", err)
			continue
		}
		jobs = append(jobs, j)
	}
	rows.Close() // #nosec G104 -- rows already fully consumed above; nothing actionable on close error

	for _, j := range jobs {
		lockedUntil := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339)
		res, err := w.db.ExecContext(ctx,
			`UPDATE jobs SET status = 'running', attempts = attempts + 1, locked_until = ?
			 WHERE id = ? AND status = 'pending'`,
			lockedUntil, j.id)
		if err != nil {
			w.logger.Error("worker: claim job", "error", err, "job_id", j.id)
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // claimed by another worker
		}
		j.attempts++

		if err := w.processJob(ctx, j.typ, j.payload); err != nil {
			w.logger.Error("worker: process job", "error", err, "job_id", j.id, "type", j.typ)
			finishedAt := time.Now().UTC().Format(time.RFC3339Nano)
			if j.attempts >= j.maxAttempts {
				if _, uerr := w.db.ExecContext(ctx,
					`UPDATE jobs SET status = 'failed', last_error = ?, finished_at = ? WHERE id = ?`,
					err.Error(), finishedAt, j.id); uerr != nil {
					w.logger.Error("worker: mark job failed", "error", uerr, "job_id", j.id)
				}
				if j.typ == "webhook.deliver" {
					w.markDeliveryFailed(ctx, j.payload)
				}
			} else {
				runAt := time.Now().UTC().Add(backoff(j.attempts)).Format(time.RFC3339)
				if _, uerr := w.db.ExecContext(ctx,
					`UPDATE jobs SET status = 'pending', last_error = ?, run_at = ? WHERE id = ?`,
					err.Error(), runAt, j.id); uerr != nil {
					w.logger.Error("worker: requeue job", "error", uerr, "job_id", j.id)
				}
			}
		} else {
			// Conditional on still-running: if the lock expired mid-job, the reaper
			// may have reset this row to pending and another pass may already own
			// the retry — a stale completion must not overwrite that state.
			res, uerr := w.db.ExecContext(ctx,
				`UPDATE jobs SET status = 'done', finished_at = ? WHERE id = ? AND status = 'running'`,
				time.Now().UTC().Format(time.RFC3339Nano), j.id)
			if uerr != nil {
				w.logger.Error("worker: mark job done", "error", uerr, "job_id", j.id)
			} else if n, _ := res.RowsAffected(); n == 0 {
				w.logger.Error("worker: job left running state mid-process", "job_id", j.id)
			}
		}
	}
}

func backoff(attempt int) time.Duration {
	if attempt == 1 {
		return 60 * time.Second
	}
	return 5 * time.Minute
}

func (w *Worker) processJob(ctx context.Context, typ, payload string) error {
	if fn, ok := w.handlers[typ]; ok {
		return fn(ctx, payload)
	}
	switch typ {
	case "webhook.deliver":
		return w.deliverWebhook(ctx, payload)
	case "reminder.send":
		return w.sendReminder(ctx, payload)
	case "sms.send":
		return w.sendSMS(ctx, payload)
	default:
		return fmt.Errorf("worker: unknown job type %q", typ)
	}
}

func (w *Worker) sendReminder(ctx context.Context, payload string) error {
	var p struct {
		BookingID   string `json:"booking_id"`
		HoursBefore int    `json:"hours_before"`
	}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return fmt.Errorf("worker: reminder: parse payload: %w", err)
	}

	// One query: join bookings → event_types → users (assigned host).
	// Also load notify_reminder pref and msg_reminder custom note.
	// Skip if booking is deleted or no longer confirmed.
	var d mailer.BookingData
	d.BookingID = p.BookingID
	var startAt, endAt, status, hostID, createdAt string
	var locVal, msgReminder, subjReminder sql.NullString
	var notifyReminder int
	err := w.db.QueryRowContext(ctx, `
		SELECT b.status, b.start_at, b.end_at, b.location_value, b.host_id, b.created_at,
		       et.name, et.slug, et.msg_reminder, et.subj_reminder,
		       u.name, u.email, COALESCE(u.notify_reminder, 1)
		FROM bookings b
		JOIN event_types et ON et.id = b.event_type_id
		JOIN users u ON u.id = b.host_id
		WHERE b.id = ?`, p.BookingID).
		Scan(&status, &startAt, &endAt, &locVal, &hostID, &createdAt,
			&d.EventTypeName, &d.EventTypeSlug, &msgReminder, &subjReminder,
			&d.HostName, &d.HostEmail, &notifyReminder)
	if err == sql.ErrNoRows {
		return nil // booking deleted; skip silently
	}
	if err != nil {
		return fmt.Errorf("worker: reminder: load booking: %w", err)
	}
	if status != "confirmed" {
		return nil // cancelled or otherwise; skip silently
	}
	if notifyReminder == 0 {
		return nil // host has disabled reminder emails
	}

	var parseErr error
	if d.StartAt, parseErr = time.Parse(time.RFC3339Nano, startAt); parseErr != nil {
		return fmt.Errorf("worker: reminder: parse start_at %q: %w", startAt, parseErr)
	}
	if d.EndAt, parseErr = time.Parse(time.RFC3339Nano, endAt); parseErr != nil {
		return fmt.Errorf("worker: reminder: parse end_at %q: %w", endAt, parseErr)
	}
	if locVal.Valid {
		d.LocationValue = locVal.String
	}
	if msgReminder.Valid {
		d.CustomNote = msgReminder.String
	}
	if subjReminder.Valid {
		d.SubjectOverride = subjReminder.String
	}

	if err := w.enqueueReminderWebhook(ctx, p.BookingID, p.HoursBefore, hostID, status, createdAt, d); err != nil {
		return err
	}

	// Load organizer attendee.
	var locale string
	orgErr := w.db.QueryRowContext(ctx, `
		SELECT name, email, iana_timezone, locale
		FROM booking_attendees WHERE booking_id = ? AND is_organizer = 1`, p.BookingID).
		Scan(&d.OrganizerName, &d.OrganizerEmail, &d.OrganizerTimezone, &locale)
	if orgErr == sql.ErrNoRows {
		return nil // no organizer attendee (data integrity gap); skip silently
	}
	if orgErr != nil {
		return fmt.Errorf("worker: reminder: load organizer: %w", orgErr)
	}
	d.Locale = i18n.Get(locale)

	// Brand the reminder email with the instance wordmark/logo/banner. Reminders
	// used to read business_name/logo_url straight from server_settings here, which
	// skipped the relative→absolute URL step and never loaded the banner, so mail
	// clients rendered a broken <img src="/branding/logo?..."> (#167). The shared
	// branding package is now the only place that does this.
	branding.Load(ctx, w.db).ApplyTo(&d, w.publicURL)

	if err := mailer.SendReminder(ctx, w.mailer, d); err != nil {
		return fmt.Errorf("worker: reminder: send: %w", err)
	}
	return nil
}

// loadSMSConfig reads the SMS provider settings off the single server_settings
// row (migration 00079). Missing columns never happen — the migration adds them
// with defaults — so scan errors are real failures.
func (w *Worker) loadSMSConfig(ctx context.Context) (sms.Config, int, error) {
	var c sms.Config
	var dailyLimit int
	var tokenEnc, tokenLegacy string
	err := w.db.QueryRowContext(ctx, `
		SELECT sms_provider, sms_webhook_url, sms_twilio_sid, sms_twilio_token_enc,
		       sms_twilio_token, sms_twilio_from, sms_daily_limit
		FROM server_settings WHERE id = 1`).
		Scan(&c.Provider, &c.WebhookURL, &c.TwilioSID, &tokenEnc,
			&tokenLegacy, &c.TwilioFrom, &dailyLimit)
	if err != nil {
		return c, dailyLimit, err
	}
	switch {
	case tokenEnc != "":
		tok, derr := secret.Decrypt(w.encKey, tokenEnc)
		if derr != nil {
			return c, dailyLimit, fmt.Errorf("worker: sms: decrypt twilio token: %w", derr)
		}
		c.TwilioToken = tok
	case tokenLegacy != "":
		// Rows written before sms_twilio_token_enc existed still hold cleartext.
		// Use it for this send, then re-encrypt and blank the plaintext column —
		// a lazy one-time migration so Litestream backups stop carrying the secret.
		c.TwilioToken = tokenLegacy
		if enc, eerr := secret.Encrypt(w.encKey, tokenLegacy); eerr == nil {
			if _, uerr := w.db.ExecContext(ctx, `
				UPDATE server_settings
				SET sms_twilio_token_enc = ?, sms_twilio_token = ''
				WHERE id = 1`, enc); uerr != nil {
				w.logger.WarnContext(ctx, "sms: twilio token lazy re-encrypt failed", "error", uerr)
			}
		}
	}
	return c, dailyLimit, nil
}

// Per-recipient cooldown (M11): the global daily segment cap does nothing for
// an anonymous booker aiming confirmations at one victim phone. Sends to the
// same normalized number are limited to a minimum spacing and an hourly cap.
const (
	smsRecipientMinInterval = 5 * time.Minute
	smsRecipientMaxPerHour  = 3
)

// smsRecipientOnCooldown reports whether a send to phone would violate the
// per-recipient cooldown, by replaying the last hour of sms_log (already the
// table of record for sends — no new table, and skipped/failed rows don't
// count against the victim's quota). Numbers are compared digits-only so
// "+1 (555) 123-4567" and "+15551234567" are the same recipient.
func (w *Worker) smsRecipientOnCooldown(ctx context.Context, phone string, now time.Time) (bool, error) {
	norm := sms.NormalizePhone(phone)
	since := now.Add(-time.Hour).Format(time.RFC3339Nano)
	rows, err := w.db.QueryContext(ctx, `
		SELECT to_phone, created_at FROM sms_log
		WHERE status = 'sent' AND created_at >= ?`, since)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	sent := 0
	var last time.Time
	for rows.Next() {
		var to, createdAt string
		if err := rows.Scan(&to, &createdAt); err != nil {
			return false, err
		}
		if sms.NormalizePhone(to) != norm {
			continue
		}
		sent++
		if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil && t.After(last) {
			last = t
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if sent >= smsRecipientMaxPerHour {
		return true, nil
	}
	return !last.IsZero() && now.Sub(last) < smsRecipientMinInterval, nil
}

// smsSegmentsSentToday sums billed segments logged during the current UTC day —
// the unit calrs-style daily limits count in.
func (w *Worker) smsSegmentsSentToday(ctx context.Context, now time.Time) (int, error) {
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	var total sql.NullInt64
	err := w.db.QueryRowContext(ctx, `
		SELECT SUM(segments) FROM sms_log
		WHERE status = 'sent' AND created_at >= ? AND created_at < ?`,
		dayStart.Format(time.RFC3339Nano), dayEnd.Format(time.RFC3339Nano)).Scan(&total)
	return int(total.Int64), err
}

// sendSMS handles an sms.send job: text the booking's organizer attendee on
// confirmation or at a reminder time (migration 00079). A job that finds no
// phone, a disabled provider, or an exhausted daily segment cap is logged in
// sms_log as 'skipped' and finishes quietly — it must not retry forever.
func (w *Worker) sendSMS(ctx context.Context, payload string) error {
	var p struct {
		BookingID   string `json:"booking_id"`
		Kind        string `json:"kind"` // "confirmation" | "reminder"
		HoursBefore int    `json:"hours_before,omitempty"`
	}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return fmt.Errorf("worker: sms: parse payload: %w", err)
	}

	cfg, dailyLimit, err := w.loadSMSConfig(ctx)
	if err != nil {
		return fmt.Errorf("worker: sms: load config: %w", err)
	}
	if !cfg.Enabled() {
		return nil // provider off — nothing was ever supposed to send
	}

	var status, startAt, etName, phone, orgName string
	err = w.db.QueryRowContext(ctx, `
		SELECT b.status, b.start_at, et.name,
		       COALESCE(a.phone, ''), a.name
		FROM bookings b
		JOIN event_types et ON et.id = b.event_type_id
		JOIN booking_attendees a ON a.booking_id = b.id AND a.is_organizer = 1
		WHERE b.id = ?`, p.BookingID).
		Scan(&status, &startAt, &etName, &phone, &orgName)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("worker: sms: load booking: %w", err)
	}
	if status != "confirmed" {
		return nil
	}
	if !sms.ValidPhone(phone) {
		w.logSMS(ctx, p.BookingID, phone, "", 0, cfg.Provider, "skipped", "no valid phone")
		return nil
	}
	// Per-recipient cooldown — an anonymous booker must not be able to spam one
	// victim's phone, even well under the global daily segment cap.
	cool, err := w.smsRecipientOnCooldown(ctx, phone, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("worker: sms: recipient cooldown check: %w", err)
	}
	if cool {
		w.logSMS(ctx, p.BookingID, phone, "", 0, cfg.Provider, "skipped", "recipient cooldown")
		return nil
	}

	start, err := time.Parse(time.RFC3339Nano, startAt)
	if err != nil {
		return fmt.Errorf("worker: sms: parse start_at %q: %w", startAt, err)
	}
	var body string
	if p.Kind == "reminder" {
		body = fmt.Sprintf("Reminder: %s starts %s", etName,
			start.UTC().Format("2006-01-02 15:04 UTC"))
	} else {
		body = fmt.Sprintf("Booked: %s on %s", etName,
			start.UTC().Format("2006-01-02 15:04 UTC"))
	}

	segments := sms.Segments(body)
	if dailyLimit > 0 {
		used, err := w.smsSegmentsSentToday(ctx, time.Now().UTC())
		if err != nil {
			return fmt.Errorf("worker: sms: count daily segments: %w", err)
		}
		if used+segments > dailyLimit {
			w.logSMS(ctx, p.BookingID, phone, body, segments, cfg.Provider, "skipped", "daily segment limit reached")
			return nil
		}
	}

	sendErr := sms.New(cfg, w.logger, w.webhookAllowedCIDRs).Send(ctx, phone, body, p.BookingID, p.Kind)
	if sendErr != nil {
		w.logSMS(ctx, p.BookingID, phone, body, segments, cfg.Provider, "failed", sendErr.Error())
		return fmt.Errorf("worker: sms: send: %w", sendErr)
	}
	w.logSMS(ctx, p.BookingID, phone, body, segments, cfg.Provider, "sent", "")
	return nil
}

func (w *Worker) logSMS(ctx context.Context, bookingID, to, body string, segments int, provider, status, errMsg string) {
	if _, err := w.db.ExecContext(ctx, `
		INSERT INTO sms_log (id, booking_id, to_phone, body, segments, provider, status, error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uid.New(), bookingID, to, body, segments, provider, status, errMsg); err != nil {
		w.logger.ErrorContext(ctx, "worker: sms: write sms_log", "error", err)
	}
}

// enqueueReminderWebhook raises booking.reminder for the reminder being sent. It runs
// after the same checks that gate the email (booking still confirmed, host's
// notify_reminder on), so an external SMS/push sender stays off whenever the email
// would. It runs before the email: if sending the email fails the job retries, and the
// delivery key (booking, hours_before, start) collapses the second enqueue, so the
// receiver never gets the same reminder twice. A reschedule changes start_at and
// therefore the key, so the new time gets its own reminder.
func (w *Worker) enqueueReminderWebhook(ctx context.Context, bookingID string, hoursBefore int,
	hostID, status, createdAt string, d mailer.BookingData) error {
	start := d.StartAt.UTC().Format(time.RFC3339)
	created := createdAt
	if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
		created = t.UTC().Format(time.RFC3339)
	}
	key := fmt.Sprintf("booking.reminder|%s|%d|%s", bookingID, hoursBefore, start)
	if err := w.svc.EnqueueOnce(ctx, "booking.reminder", webhook.BookingPayload{
		ID:            bookingID,
		EventTypeSlug: d.EventTypeSlug,
		HostID:        hostID,
		StartAt:       start,
		EndAt:         d.EndAt.UTC().Format(time.RFC3339),
		Status:        status,
		LocationValue: d.LocationValue,
		CreatedAt:     created,
		HoursBefore:   hoursBefore,
	}, key); err != nil {
		return fmt.Errorf("worker: reminder: enqueue booking.reminder webhook: %w", err)
	}
	return nil
}

func (w *Worker) deliverWebhook(ctx context.Context, jobPayload string) error {
	var p struct {
		WebhookDeliveryID string `json:"webhook_delivery_id"`
	}
	if err := json.Unmarshal([]byte(jobPayload), &p); err != nil {
		return fmt.Errorf("worker: parse job payload: %w", err)
	}

	var (
		deliveryPayload string
		event           string
		webhookURL      string
		secretEnc       string
	)
	err := w.db.QueryRowContext(ctx, `
		SELECT d.payload, d.event, wh.url, wh.secret_enc
		FROM webhook_deliveries d
		JOIN webhooks wh ON wh.id = d.webhook_id
		WHERE d.id = ?`, p.WebhookDeliveryID).
		Scan(&deliveryPayload, &event, &webhookURL, &secretEnc)
	if err == sql.ErrNoRows {
		return nil // delivery or webhook deleted; skip silently
	}
	if err != nil {
		return fmt.Errorf("worker: fetch delivery: %w", err)
	}

	secret, err := w.svc.DecryptSecret(secretEnc)
	if err != nil {
		return fmt.Errorf("worker: decrypt secret: %w", err)
	}

	payloadBytes := []byte(deliveryPayload)
	sig := webhook.Sign(secret, payloadBytes)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL,
		bytes.NewReader(payloadBytes))
	if err != nil {
		return fmt.Errorf("worker: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Calnode-Signature", sig)
	req.Header.Set("X-Calnode-Event", event)
	req.Header.Set("X-Calnode-Delivery", p.WebhookDeliveryID)

	resp, err := w.httpClient.Do(req)
	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		// Transient transport failure: the job retries, so the delivery is
		// still in flight — record it as pending, not failed. Terminal state
		// is set by markDeliveryFailed when the job exhausts its attempts.
		if _, uerr := w.db.ExecContext(ctx, `
			UPDATE webhook_deliveries
			SET status = 'pending', attempt_count = attempt_count + 1, last_attempted_at = ?
			WHERE id = ?`, now, p.WebhookDeliveryID); uerr != nil {
			w.logger.Error("worker: mark webhook delivery pending", "error", uerr, "delivery_id", p.WebhookDeliveryID)
		}
		return fmt.Errorf("worker: http post: %w", err)
	}
	defer func() {
		// Draining/closing a response body we're done with — no action possible on either error.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)) // #nosec G104
		resp.Body.Close()                                            // #nosec G104
	}()

	status := "success"
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status = "pending"
	}
	if _, uerr := w.db.ExecContext(ctx, `
		UPDATE webhook_deliveries
		SET status = ?, response_status = ?, attempt_count = attempt_count + 1, last_attempted_at = ?
		WHERE id = ?`, status, resp.StatusCode, now, p.WebhookDeliveryID); uerr != nil {
		w.logger.Error("worker: record webhook delivery result", "error", uerr, "delivery_id", p.WebhookDeliveryID)
	}

	if status == "pending" && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return fmt.Errorf("worker: endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// markDeliveryFailed flips a webhook delivery to terminal 'failed' when its job
// exhausts all attempts. Per-attempt failures stay 'pending' (still in flight),
// so the deliveries UI only shows failure when retries are done.
func (w *Worker) markDeliveryFailed(ctx context.Context, jobPayload string) {
	var p struct {
		WebhookDeliveryID string `json:"webhook_delivery_id"`
	}
	if err := json.Unmarshal([]byte(jobPayload), &p); err != nil {
		return
	}
	if p.WebhookDeliveryID == "" {
		return
	}
	if _, err := w.db.ExecContext(ctx,
		`UPDATE webhook_deliveries SET status = 'failed' WHERE id = ? AND status != 'success'`,
		p.WebhookDeliveryID); err != nil {
		w.logger.Error("worker: mark webhook delivery failed", "error", err, "delivery_id", p.WebhookDeliveryID)
	}
}

// expirePendingRequests auto-declines pending approval requests whose event
// type configured request_expiry_minutes and whose age exceeds it. created_at is
// parsed in Go (it is stored RFC3339Nano, so a string cutoff can't compare).
// The conditional UPDATE keeps a host's simultaneous manual decision winning:
// whoever writes first owns the outcome.
func (w *Worker) expirePendingRequests(ctx context.Context, nowT time.Time) {
	rows, err := w.db.QueryContext(ctx, `
		SELECT b.id, b.start_at, b.end_at, b.location_value, b.host_id, b.created_at,
		       et.name, et.slug, et.request_expiry_minutes
		FROM bookings b JOIN event_types et ON et.id = b.event_type_id
		WHERE b.status = 'confirmed' AND b.approval_state = 'pending'
		  AND et.request_expiry_minutes > 0`)
	if err != nil {
		w.logger.Error("worker: expire pending requests: query", "error", err)
		return
	}
	type req struct {
		id, hostID, startAt, endAt, createdAt, etName, etSlug string
		locVal                                                sql.NullString
		expiryMinutes                                         int
	}
	var reqs []req
	for rows.Next() {
		var q req
		if err := rows.Scan(&q.id, &q.startAt, &q.endAt, &q.locVal, &q.hostID, &q.createdAt,
			&q.etName, &q.etSlug, &q.expiryMinutes); err != nil {
			w.logger.Error("worker: expire pending requests: scan", "error", err)
			continue
		}
		reqs = append(reqs, q)
	}
	rows.Close() // #nosec G104 -- fully consumed

	for _, q := range reqs {
		created, err := time.Parse(time.RFC3339Nano, q.createdAt)
		if err != nil {
			w.logger.Error("worker: expire pending requests: parse created_at", "error", err, "booking_id", q.id)
			continue
		}
		if nowT.Before(created.Add(time.Duration(q.expiryMinutes) * time.Minute)) {
			continue
		}
		res, err := w.db.ExecContext(ctx, `
			UPDATE bookings SET approval_state = 'expired', updated_at = ?
			WHERE id = ? AND approval_state = 'pending'`,
			nowT.Format(time.RFC3339Nano), q.id)
		if err != nil {
			w.logger.Error("worker: expire pending requests: update", "error", err, "booking_id", q.id)
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // host decided first
		}
		w.expireRequestSideEffects(ctx, q.id, q.hostID, q.startAt, q.endAt, q.createdAt,
			q.locVal.String, q.etName, q.etSlug)
	}
}

// expireRequestSideEffects sends the "request expired" attendee email and the
// booking.expired webhook for one request. Failures are logged, never fatal —
// the state transition already happened.
func (w *Worker) expireRequestSideEffects(ctx context.Context, bookingID, hostID,
	startAt, endAt, createdAt, locVal, etName, etSlug string) {
	start, _ := time.Parse(time.RFC3339Nano, startAt)
	end, _ := time.Parse(time.RFC3339Nano, endAt)
	created := createdAt
	if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
		created = t.UTC().Format(time.RFC3339)
	}
	if w.svc != nil {
		if err := w.svc.EnqueueOnce(ctx, "booking.expired", webhook.BookingPayload{
			ID:            bookingID,
			EventTypeSlug: etSlug,
			HostID:        hostID,
			StartAt:       start.UTC().Format(time.RFC3339),
			EndAt:         end.UTC().Format(time.RFC3339),
			Status:        "confirmed",
			LocationValue: locVal,
			CreatedAt:     created,
		}, "booking.expired|"+bookingID); err != nil {
			w.logger.Error("worker: expire pending requests: webhook", "error", err, "booking_id", bookingID)
		}
	}

	var d mailer.BookingData
	var locale string
	orgErr := w.db.QueryRowContext(ctx, `
		SELECT name, email, iana_timezone, locale
		FROM booking_attendees WHERE booking_id = ? AND is_organizer = 1`, bookingID).
		Scan(&d.OrganizerName, &d.OrganizerEmail, &d.OrganizerTimezone, &locale)
	if orgErr != nil {
		return // no attendee to notify
	}
	d.BookingID = bookingID
	d.EventTypeName = etName
	d.EventTypeSlug = etSlug
	d.StartAt = start
	d.EndAt = end
	d.LocationValue = locVal
	d.BaseURL = w.publicURL
	d.Locale = i18n.Get(locale)
	branding.Load(ctx, w.db).ApplyTo(&d, w.publicURL)
	if err := mailer.SendExpiredToAttendee(ctx, w.mailer, d); err != nil {
		w.logger.Error("worker: expire pending requests: mail", "error", err, "booking_id", bookingID)
	}
}
