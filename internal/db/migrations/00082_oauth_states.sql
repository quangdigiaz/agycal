-- +goose Up

-- Single-use OAuth state nonces for the calendar/Zoom connect flows. The
-- encrypted state token carries the nonce; the callback deletes the row
-- atomically, so a replayed state finds no row and is rejected.
CREATE TABLE oauth_states (
    nonce      TEXT PRIMARY KEY,           -- 16-byte crypto-random hex
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL DEFAULT '',   -- sessions.id of the initiating browser; '' for API-key callers
    provider   TEXT NOT NULL,              -- 'google' | 'microsoft' | 'zoom'
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_oauth_states_created ON oauth_states(created_at);

-- +goose Down

DROP INDEX IF EXISTS idx_oauth_states_created;
DROP TABLE IF EXISTS oauth_states;
