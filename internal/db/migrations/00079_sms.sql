-- +goose Up
-- P5: SMS notifications (clean-room port of calrs-style SMS reminders).
-- Provider config lives on the single server_settings row; sending is logged
-- per billed segment so a daily cap can be enforced like calrs' daily limit.

ALTER TABLE booking_attendees ADD COLUMN phone TEXT NOT NULL DEFAULT '';
ALTER TABLE event_types ADD COLUMN sms_confirmation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE event_types ADD COLUMN sms_reminders    INTEGER NOT NULL DEFAULT 0;

ALTER TABLE server_settings ADD COLUMN sms_provider        TEXT    NOT NULL DEFAULT '';
ALTER TABLE server_settings ADD COLUMN sms_webhook_url     TEXT    NOT NULL DEFAULT '';
ALTER TABLE server_settings ADD COLUMN sms_twilio_sid      TEXT    NOT NULL DEFAULT '';
ALTER TABLE server_settings ADD COLUMN sms_twilio_token    TEXT    NOT NULL DEFAULT '';
ALTER TABLE server_settings ADD COLUMN sms_twilio_from     TEXT    NOT NULL DEFAULT '';
ALTER TABLE server_settings ADD COLUMN sms_daily_limit     INTEGER NOT NULL DEFAULT 1000;

CREATE TABLE sms_log (
    id         TEXT    PRIMARY KEY,
    booking_id TEXT    REFERENCES bookings(id) ON DELETE SET NULL,
    to_phone   TEXT    NOT NULL,
    body       TEXT    NOT NULL,
    segments   INTEGER NOT NULL DEFAULT 1,
    provider   TEXT    NOT NULL,
    status     TEXT    NOT NULL,           -- sent | failed | skipped
    error      TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_sms_log_created ON sms_log(created_at);

-- +goose Down
DROP TABLE IF EXISTS sms_log;
-- SQLite does not support DROP COLUMN; added columns remain (harmless defaults).
