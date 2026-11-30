package worker_test

import (
	"context"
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
