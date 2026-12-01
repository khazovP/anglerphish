-- +goose Up
ALTER TABLE pages ADD COLUMN site_name VARCHAR(255) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE pages DROP COLUMN site_name;