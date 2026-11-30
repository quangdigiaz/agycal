-- +goose Up
-- Host approval (clean-room port of calrs' "requires confirmation" flow, spec:
-- _tasks/research/2026-11-30_calrs-feature-gap.md P1). A booking on an event type
-- with requires_confirmation=1 is inserted with approval_state='pending' and its
-- confirmation side-effects (calendar write, booking.created webhook, emails)
-- are deferred until a host approves. 'none' means the event type never asked.
--
-- approval_state stays a separate column instead of extending status' CHECK:
-- SQLite cannot ALTER a CHECK constraint, and rebuilding `bookings` would have
-- to recreate every dependent index. Readers that only care about
-- confirmed-vs-cancelled keep working; pending-aware readers filter
-- approval_state explicitly.
ALTER TABLE event_types ADD COLUMN requires_confirmation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE event_types ADD COLUMN pending_blocks_slot   INTEGER NOT NULL DEFAULT 1;
ALTER TABLE event_types ADD COLUMN request_expiry_minutes INTEGER NOT NULL DEFAULT 0;

ALTER TABLE bookings ADD COLUMN approval_state TEXT NOT NULL DEFAULT 'none';

CREATE INDEX IF NOT EXISTS idx_bookings_approval_pending
    ON bookings (approval_state) WHERE approval_state = 'pending';

-- The same-start hold index from 00001 must release declined/expired requests,
-- or a rejected request would block its exact start time forever. Pending
-- requests stay in the index regardless of pending_blocks_slot: exact-time
-- dedup is harmless, and the index can't see event_types anyway — the overlap
-- check in booking.Service is what honours pending_blocks_slot.
DROP INDEX IF EXISTS idx_bookings_no_double;
CREATE UNIQUE INDEX idx_bookings_no_double
    ON bookings (host_id, start_at)
    WHERE status != 'cancelled'
      AND approval_state NOT IN ('declined', 'expired');

-- +goose Down
DROP INDEX IF EXISTS idx_bookings_no_double;
CREATE UNIQUE INDEX idx_bookings_no_double
    ON bookings (host_id, start_at) WHERE status != 'cancelled';
DROP INDEX IF EXISTS idx_bookings_approval_pending;
ALTER TABLE bookings DROP COLUMN approval_state;
ALTER TABLE event_types DROP COLUMN request_expiry_minutes;
ALTER TABLE event_types DROP COLUMN pending_blocks_slot;
ALTER TABLE event_types DROP COLUMN requires_confirmation;
