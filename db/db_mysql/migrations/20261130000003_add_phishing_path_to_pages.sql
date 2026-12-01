-- +goose Up
ALTER TABLE pages ADD COLUMN phishing_path VARCHAR(255) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE pages DROP COLUMN phishing_path;
