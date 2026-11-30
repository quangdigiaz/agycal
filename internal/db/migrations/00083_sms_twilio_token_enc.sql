-- +goose Up
-- Encrypt the Twilio auth token at rest like every other server_settings secret
-- (smtp_pass_enc, resend_api_key_enc): sms_twilio_token was written in plaintext,
-- so the cleartext landed in Litestream backups. The legacy column stays — the
-- worker drains it lazily (loadSMSConfig re-encrypts and blanks it on read) and
-- UpdateSMSSettings blanks it on every save.
ALTER TABLE server_settings ADD COLUMN sms_twilio_token_enc TEXT NOT NULL DEFAULT '';

-- +goose Down
-- SQLite doesn't support DROP COLUMN before v3.35; leave the column in place.
