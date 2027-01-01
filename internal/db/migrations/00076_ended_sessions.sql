-- SPDX-FileCopyrightText: 2027 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- An ended session keeps its row, emptied and marked, until no request can
-- still be holding it: a request writes the session it loaded when it ends,
-- and a deleted row would be written back.
ALTER TABLE sessions ADD COLUMN ended INTEGER NOT NULL DEFAULT 0;

-- +goose Down

-- An older program knows no mark and would read an emptied row as a session.
DELETE FROM sessions WHERE ended <> 0;
ALTER TABLE sessions DROP COLUMN ended;
