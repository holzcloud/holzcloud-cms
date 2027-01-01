-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- Session rows are keyed by a hash of the token from here on. A row written
-- before is keyed by the token itself: it matches no cookie any more, yet would
-- sit in the file, in backups and in the account page's list until it expires.
-- Everybody signs in once again.
DELETE FROM sessions;

-- +goose Down

-- The other way round the keys are hashes, and an older program, which does not
-- hash, would take such a key as a cookie value.
DELETE FROM sessions;
