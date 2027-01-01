-- SPDX-FileCopyrightText: 2026 holzcloud.ch
-- SPDX-License-Identifier: AGPL-3.0-only

-- +goose Up

-- The identity an OpenID Connect account belongs to: the issuer and the sub of
-- its first sign-in. A username at the provider can be given to somebody else,
-- the sub cannot.
ALTER TABLE users ADD COLUMN sso_issuer TEXT;
ALTER TABLE users ADD COLUMN sso_subject TEXT;

-- Set for an account that exists only through single sign-on: nobody was ever
-- told its password.
ALTER TABLE users ADD COLUMN sso_only INTEGER NOT NULL DEFAULT 0;

CREATE UNIQUE INDEX idx_users_sso_subject ON users(sso_issuer, sso_subject)
    WHERE sso_subject IS NOT NULL;

-- A secret parked for a first second factor was shown without a password
-- question. Such a setup starts again; the setup screen says so.
UPDATE users SET totp_pending_secret = '';

-- The accounts written before stay unmarked. Which of the ones single sign-on
-- created has had a password set since is recorded nowhere, and an account with
-- a password must be asked for it.

-- +goose Down

DROP INDEX IF EXISTS idx_users_sso_subject;

ALTER TABLE users DROP COLUMN sso_only;
ALTER TABLE users DROP COLUMN sso_subject;
ALTER TABLE users DROP COLUMN sso_issuer;
