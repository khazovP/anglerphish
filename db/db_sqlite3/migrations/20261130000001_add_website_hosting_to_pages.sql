-- +goose Up
ALTER TABLE pages ADD COLUMN is_website BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN domain VARCHAR(255) NOT NULL DEFAULT '';
ALTER TABLE pages ADD COLUMN entry_point VARCHAR(255) NOT NULL DEFAULT 'index.html';

-- +goose Down
-- SQLite does not support DROP COLUMN in older versions; migration is intentionally left empty