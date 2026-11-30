-- Author: Devin (Devin)
-- +goose Up
-- NULL identifies legacy checkouts; never backfill from a possibly changed event price.
ALTER TABLE bookings ADD COLUMN checkout_expected_amount INTEGER;
ALTER TABLE bookings ADD COLUMN checkout_expected_currency TEXT;

-- +goose Down
ALTER TABLE bookings DROP COLUMN checkout_expected_currency;
ALTER TABLE bookings DROP COLUMN checkout_expected_amount;
