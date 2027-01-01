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

-- The accounts single sign-on created before this column existed, as the
-- activity log remembers them. The address is compared as well as the id,
-- because the id of a deleted account can be given out again. A row whose
-- metadata is not JSON must not stop the upgrade.
UPDATE users SET sso_only = 1
 WHERE sso_username IS NOT NULL
   AND EXISTS (
       SELECT 1 FROM activity_log a
        WHERE a.action = 'user.create'
          AND a.entity_type = 'user'
          AND a.entity_id = users.id
          AND a.actor_email = users.email COLLATE NOCASE
          AND CASE WHEN json_valid(a.metadata)
                   THEN json_extract(a.metadata, '$.via') END IN ('sso', 'oidc')
   );

-- +goose Down

DROP INDEX IF EXISTS idx_users_sso_subject;

ALTER TABLE users DROP COLUMN sso_only;
ALTER TABLE users DROP COLUMN sso_subject;
ALTER TABLE users DROP COLUMN sso_issuer;
