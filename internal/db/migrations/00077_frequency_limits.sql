-- +goose Up
-- Frequency limits (P3, clean-room port of calrs' booking-limits spec —
-- _tasks/plans/2026-11-30_frequency-limits.md). NULL = no limit. When
-- limit_per_member is on, the window counts apply to each assigned host
-- across ALL event types ("a doctor can take at most N bookings/day"),
-- instead of to the event type as a whole.
ALTER TABLE event_types ADD COLUMN limit_per_day INTEGER;
ALTER TABLE event_types ADD COLUMN limit_per_week INTEGER;
ALTER TABLE event_types ADD COLUMN limit_per_month INTEGER;
ALTER TABLE event_types ADD COLUMN limit_per_year INTEGER;
ALTER TABLE event_types ADD COLUMN limit_per_member INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE event_types DROP COLUMN limit_per_day;
ALTER TABLE event_types DROP COLUMN limit_per_week;
ALTER TABLE event_types DROP COLUMN limit_per_month;
ALTER TABLE event_types DROP COLUMN limit_per_year;
ALTER TABLE event_types DROP COLUMN limit_per_member;
