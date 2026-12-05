-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up
ALTER TABLE templates ADD COLUMN is_builtin INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE templates DROP COLUMN is_builtin;
