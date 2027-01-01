-- SPDX-FileCopyrightText: 2027 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- Whether a key may see the customers in orders. A permission of its own, which
-- no level implies: off for every key and every waiting code there already is.
ALTER TABLE ai_tokens ADD COLUMN can_read_customers INTEGER NOT NULL DEFAULT 0 CHECK (can_read_customers IN (0, 1));
ALTER TABLE oauth_codes ADD COLUMN can_read_customers INTEGER NOT NULL DEFAULT 0 CHECK (can_read_customers IN (0, 1));

-- The refresh secrets a connection has replaced, as digests. One that is
-- presented again was copied, and the connection it belonged to is ended.
CREATE TABLE oauth_refresh_used (
    refresh_hash TEXT NOT NULL PRIMARY KEY,
    token_id     INTEGER NOT NULL REFERENCES ai_tokens(id) ON DELETE CASCADE,
    used_at      TEXT NOT NULL
) STRICT;

CREATE INDEX oauth_refresh_used_token ON oauth_refresh_used (token_id);

-- +goose Down

DROP TABLE oauth_refresh_used;
ALTER TABLE oauth_codes DROP COLUMN can_read_customers;
ALTER TABLE ai_tokens DROP COLUMN can_read_customers;
