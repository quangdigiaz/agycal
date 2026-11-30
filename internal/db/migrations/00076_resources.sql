-- +goose Up
-- Shared resources (P2, clean-room port of calrs' rooms/resources spec —
-- _tasks/plans/2026-11-30_resources.md). A resource is anything a booking can
-- consume for its duration: a room, a chair, a machine. Event types link to a
-- pool of resources; booking picks one that still has capacity in the window,
-- so a 3-room spa can take 3 overlapping bookings but not a 4th.
CREATE TABLE resources (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT,
    capacity    INTEGER NOT NULL DEFAULT 1 CHECK (capacity > 0),
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE event_type_resources (
    event_type_id TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
    resource_id   TEXT NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    PRIMARY KEY (event_type_id, resource_id)
);

CREATE TABLE booking_resources (
    booking_id  TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    resource_id TEXT NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    PRIMARY KEY (booking_id, resource_id)
);

CREATE INDEX IF NOT EXISTS idx_booking_resources_resource
    ON booking_resources (resource_id, booking_id);

-- +goose Down
DROP TABLE IF EXISTS booking_resources;
DROP TABLE IF EXISTS event_type_resources;
DROP TABLE IF EXISTS resources;
