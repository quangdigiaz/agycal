package worker_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/calnode/calnode/internal/secret"
	"github.com/calnode/calnode/internal/worker"
)

// A pre-00081 row still holds the Twilio token in the plaintext sms_twilio_token
// column. The next SMS job must use it for the send and lazily migrate it to
// sms_twilio_token_enc, blanking the plaintext so backups stop carrying it.
func TestWorker_smsLegacyTwilioTokenLazyMigrates(t *testing.T) {
	database, svc := setup(t)
	ctx := context.Background()

	pastRunAt := time.Now().UTC().Add(-time.Second).Format(time.RFC3339)
	bookingStart := time.Now().UTC().Add(25 * time.Hour).Format(time.RFC3339)

	database.ExecContext(ctx,
		`INSERT INTO event_types (id, user_id, slug, name, duration_minutes)
		 VALUES ('et-s1','host-01','sms-test-1','SMS Meeting',30)`)
	database.ExecContext(ctx,
		`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, status)
		 VALUES ('bk-s1','et-s1','host-01',?,?,'confirmed')`, bookingStart, bookingStart)
	database.ExecContext(ctx,
		`INSERT INTO booking_attendees (id, booking_id, name, email, iana_timezone, is_organizer, phone)
		 VALUES ('att-s1','bk-s1','Alice','alice@example.com','UTC',1,'+15551234567')`)
	// Provider 'log' sends without network; the legacy plaintext token simulates
	// a row written before sms_twilio_token_enc existed.
	database.ExecContext(ctx,
		`UPDATE server_settings SET sms_provider = 'log', sms_twilio_token = 'legacy-secret' WHERE id = 1`)
	database.ExecContext(ctx, `
		INSERT INTO jobs (id, type, payload, run_at, status, attempts, max_attempts)
		VALUES ('job-s1','sms.send','{"booking_id":"bk-s1","kind":"confirmation"}',?,'pending',0,3)`,
		pastRunAt)

	w := worker.New(database, svc, slog.Default())
	w.Poll(ctx)

	var legacy, enc string
	if err := database.QueryRowContext(ctx,
		`SELECT sms_twilio_token, sms_twilio_token_enc FROM server_settings WHERE id = 1`).
		Scan(&legacy, &enc); err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if legacy != "" {
		t.Errorf("sms_twilio_token = %q after job; want blanked", legacy)
	}
	got, err := secret.Decrypt([32]byte{}, enc)
	if err != nil {
		t.Fatalf("decrypt sms_twilio_token_enc: %v", err)
	}
	if got != "legacy-secret" {
		t.Errorf("re-encrypted token = %q; want legacy-secret", got)
	}

	var jobStatus string
	database.QueryRowContext(ctx, `SELECT status FROM jobs WHERE id = 'job-s1'`).Scan(&jobStatus)
	if jobStatus != "done" {
		t.Errorf("job status = %q; want done", jobStatus)
	}
}

// M10: the lazy re-encrypt only fires when an sms job runs. Constructing the
// worker must sweep the legacy plaintext column eagerly so a quiet install
// stops carrying cleartext in backups.
func TestWorker_bootSweepClearsLegacyTwilioToken(t *testing.T) {
	database, svc := setup(t)
	ctx := context.Background()

	database.ExecContext(ctx,
		`UPDATE server_settings SET sms_twilio_token = 'legacy-secret' WHERE id = 1`)

	worker.New(database, svc, slog.Default(), worker.WithEncKey([32]byte{}))

	var legacy, enc string
	if err := database.QueryRowContext(ctx,
		`SELECT sms_twilio_token, sms_twilio_token_enc FROM server_settings WHERE id = 1`).
		Scan(&legacy, &enc); err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if legacy != "" {
		t.Errorf("sms_twilio_token = %q after boot sweep; want blanked", legacy)
	}
	got, err := secret.Decrypt([32]byte{}, enc)
	if err != nil {
		t.Fatalf("decrypt sms_twilio_token_enc: %v", err)
	}
	if got != "legacy-secret" {
		t.Errorf("re-encrypted token = %q; want legacy-secret", got)
	}
}

// Rows where lazy-encrypt already ran (enc populated, plaintext still present
// — e.g. written before migration 00085) get the plaintext blanked at boot
// without needing a job.
func TestWorker_bootSweepBlanksPlaintextWhenEncExists(t *testing.T) {
	database, svc := setup(t)
	ctx := context.Background()

	enc, err := secret.Encrypt([32]byte{}, "already-migrated")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	database.ExecContext(ctx,
		`UPDATE server_settings SET sms_twilio_token = 'already-migrated', sms_twilio_token_enc = ? WHERE id = 1`, enc)

	worker.New(database, svc, slog.Default(), worker.WithEncKey([32]byte{}))

	var legacy string
	database.QueryRowContext(ctx,
		`SELECT sms_twilio_token FROM server_settings WHERE id = 1`).Scan(&legacy)
	if legacy != "" {
		t.Errorf("sms_twilio_token = %q after boot sweep; want blanked", legacy)
	}
}

// seedSMSBooking inserts the minimal event type + booking + attendee rows an
// sms.send job needs, with the given phone number.
func seedSMSBooking(t *testing.T, ctx context.Context, database *sql.DB, suffix, phone string) string {
	t.Helper()
	// Stagger start times: bookings has a UNIQUE (host_id, start_at) constraint.
	start := time.Now().UTC().Add(25*time.Hour + time.Duration(suffix[len(suffix)-1])*time.Hour).Format(time.RFC3339)
	for _, q := range []string{
		fmt.Sprintf(`INSERT INTO event_types (id, user_id, slug, name, duration_minutes)
		 VALUES ('et-%s','host-01','sms-%s','SMS Meeting',30)`, suffix, suffix),
		fmt.Sprintf(`INSERT INTO bookings (id, event_type_id, host_id, start_at, end_at, status)
		 VALUES ('bk-%s','et-%s','host-01','%s','%s','confirmed')`, suffix, suffix, start, start),
		fmt.Sprintf(`INSERT INTO booking_attendees (id, booking_id, name, email, iana_timezone, is_organizer, phone)
		 VALUES ('att-%s','bk-%s','Alice','alice@example.com','UTC',1,'%s')`, suffix, suffix, phone),
	} {
		if _, err := database.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed %s: %v", suffix, err)
		}
	}
	return "bk-" + suffix
}

func enqueueSMSJob(t *testing.T, ctx context.Context, database *sql.DB, jobID, bookingID string) {
	t.Helper()
	past := time.Now().UTC().Add(-time.Second).Format(time.RFC3339)
	if _, err := database.ExecContext(ctx, `
		INSERT INTO jobs (id, type, payload, run_at, status, attempts, max_attempts)
		VALUES (?,'sms.send',?,?,'pending',0,1)`,
		jobID, fmt.Sprintf(`{"booking_id":%q,"kind":"confirmation"}`, bookingID), past); err != nil {
		t.Fatalf("enqueue %s: %v", jobID, err)
	}
}

// M11: anonymous bookers can aim unlimited confirmations at one victim phone.
// A second send to the same normalized number inside the cooldown window must
// be skipped, while a different number still goes through.
func TestWorker_smsRecipientCooldown(t *testing.T) {
	database, svc := setup(t)
	ctx := context.Background()

	bk1 := seedSMSBooking(t, ctx, database, "c1", "+15551234567")
	bk2 := seedSMSBooking(t, ctx, database, "c2", "15551234567") // same digits, no '+' prefix
	bk3 := seedSMSBooking(t, ctx, database, "c3", "+447911123456")

	database.ExecContext(ctx,
		`UPDATE server_settings SET sms_provider = 'log' WHERE id = 1`)

	enqueueSMSJob(t, ctx, database, "job-c1", bk1)
	enqueueSMSJob(t, ctx, database, "job-c2", bk2)
	enqueueSMSJob(t, ctx, database, "job-c3", bk3)

	w := worker.New(database, svc, slog.Default(), worker.WithEncKey([32]byte{}))
	w.Poll(ctx)

	var sent, skipped int
	database.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sms_log WHERE status = 'sent'`).Scan(&sent)
	database.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sms_log WHERE status = 'skipped' AND error = 'recipient cooldown'`).Scan(&skipped)
	if sent != 2 {
		t.Errorf("sent = %d; want 2 (first booking + different phone)", sent)
	}
	if skipped != 1 {
		t.Errorf("cooldown skips = %d; want 1", skipped)
	}
}

// Fourth send inside an hour trips the hourly cap even when the 5-minute
// spacing would otherwise allow it.
func TestWorker_smsRecipientCooldownHourlyCap(t *testing.T) {
	database, svc := setup(t)
	ctx := context.Background()

	phone := "+15559876543"
	// Three sends already logged within the last hour, all older than 5 min.
	for i := range 3 {
		sentAt := time.Now().UTC().Add(-time.Duration(10+i) * time.Minute).Format(time.RFC3339Nano)
		if _, err := database.ExecContext(ctx, `
			INSERT INTO sms_log (id, booking_id, to_phone, body, segments, provider, status, error, created_at)
			VALUES (?, NULL, ?, 'x', 1, 'log', 'sent', '', ?)`,
			fmt.Sprintf("log-%d", i), phone, sentAt); err != nil {
			t.Fatalf("seed sms_log: %v", err)
		}
	}

	bk := seedSMSBooking(t, ctx, database, "cap", phone)
	database.ExecContext(ctx,
		`UPDATE server_settings SET sms_provider = 'log' WHERE id = 1`)
	enqueueSMSJob(t, ctx, database, "job-cap", bk)

	w := worker.New(database, svc, slog.Default(), worker.WithEncKey([32]byte{}))
	w.Poll(ctx)

	var skipped int
	database.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sms_log WHERE status = 'skipped' AND error = 'recipient cooldown'`).Scan(&skipped)
	if skipped != 1 {
		t.Errorf("cooldown skips = %d; want 1 (3 sends in the last hour)", skipped)
	}
}
