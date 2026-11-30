-- +goose Up
-- M10 follow-up to 00083: the lazy re-encrypt only runs when an sms job
-- executes, so installs with a stored cleartext token and no sms traffic keep
-- it forever (Litestream backups included). Encryption needs the app key, so
-- SQL can only blank rows where the lazy path already produced
-- sms_twilio_token_enc; the worker boot sweep handles rows still awaiting
-- encryption.
UPDATE server_settings
SET sms_twilio_token = ''
WHERE sms_twilio_token != '' AND sms_twilio_token_enc != '';

-- +goose Down
-- Clearing plaintext is one-way by design; nothing to restore.
