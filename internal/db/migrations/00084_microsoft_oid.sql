-- +goose Up

-- Durable Microsoft (Entra) identity binding for OAuth sign-in. Graph `mail` is
-- user-editable and unverified, so email alone must not decide which local user
-- a Microsoft login resolves to. The immutable oid (+ tenant tid) recorded here
-- is bound on first verified login and is authoritative afterwards.
ALTER TABLE users ADD COLUMN microsoft_oid TEXT;  -- Graph /me "id" (oid claim)
ALTER TABLE users ADD COLUMN microsoft_tid TEXT;  -- id_token "tid" (tenant)
CREATE INDEX IF NOT EXISTS idx_users_microsoft_oid ON users(microsoft_oid);

-- +goose Down

-- SQLite cannot drop columns without a rebuild; a rebuild here would silently
-- drop every column added since (see 00012 for the same warning). Down is a
-- no-op: unused columns are inert.
