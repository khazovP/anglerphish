-- +goose Up
ALTER TABLE pages ADD COLUMN phishing_path VARCHAR(255) NOT NULL DEFAULT '';

-- +goose Down
-- SQLite does not support DROP COLUMN in older versions; migration is intentionally left empty
