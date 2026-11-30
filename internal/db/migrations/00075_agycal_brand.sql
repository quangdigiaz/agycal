-- +goose Up
-- agycal rebrand: the seeded default sender name still says Calnode on any DB
-- created before the rename. Flip only rows that carry the stock default —
-- anything an operator customised is left alone. Code-level defaults (config,
-- mailer, templates) already read "agycal"; this covers the stored value.
UPDATE server_settings SET email_from_name = 'agycal' WHERE email_from_name = 'Calnode';

-- +goose Down
UPDATE server_settings SET email_from_name = 'Calnode' WHERE email_from_name = 'agycal';
