-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up
ALTER TABLE users ADD COLUMN name TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN name;
