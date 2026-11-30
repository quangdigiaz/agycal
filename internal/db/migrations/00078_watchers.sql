-- +goose Up
-- Watcher teams (P3b, clean-room port of calrs' watcher spec —
-- _tasks/plans/2026-11-30_frequency-limits.md). A watcher is a workspace
-- member attached to an event type: they SEE its bookings in their list,
-- get the host notification email when a booking lands, and can CLAIM a
-- booking to make themselves one of its hosts. Watchers never take slots by
-- default — they are not in event_type_hosts, so they do not rotate in.
CREATE TABLE event_type_watchers (
  event_type_id TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
  user_id       TEXT NOT NULL REFERENCES users(id)       ON DELETE CASCADE,
  PRIMARY KEY (event_type_id, user_id)
);

-- +goose Down
DROP TABLE event_type_watchers;
