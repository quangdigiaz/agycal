-- +goose Up
-- P6: notes on bookings (clean-room port of calrs-style notes). Two columns
-- with deliberately different visibility: guest_note is what the booker wrote
-- at booking time (host + the booker themselves may see it); host_note is the
-- host's private remark and must never leave authed host surfaces.

ALTER TABLE bookings ADD COLUMN guest_note TEXT NOT NULL DEFAULT '';
ALTER TABLE bookings ADD COLUMN host_note  TEXT NOT NULL DEFAULT '';

-- +goose Down
-- SQLite does not support DROP COLUMN; added columns remain (harmless defaults).
