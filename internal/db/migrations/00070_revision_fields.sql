-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up
-- The website's own fields belong to a version of a page as much as its text
-- does. Nullable on purpose: NULL is a revision from before this column, which
-- says nothing about the fields, and '' is a page that had none.
ALTER TABLE page_revisions ADD COLUMN fields TEXT;

-- +goose Down
ALTER TABLE page_revisions DROP COLUMN fields;
