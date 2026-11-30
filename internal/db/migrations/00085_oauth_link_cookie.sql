-- +goose Up

-- Browser binding for OAuth connect states. Previously a state minted via an
-- API-key call (no session) was a bearer token: whoever completed consent
-- attached their provider account to the initiating user. The connect endpoint
-- now also issues a random `calnode_oauth_link` cookie; its HMAC is stored here
-- and the callback must present either the recorded session or this cookie.
ALTER TABLE oauth_states ADD COLUMN cookie_hash TEXT NOT NULL DEFAULT '';

-- +goose Down

-- SQLite cannot drop columns without a rebuild; a rebuild here would silently
-- drop every column added since. Down is a no-op: an unused column is inert.
