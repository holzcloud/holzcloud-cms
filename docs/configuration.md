<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Configuration

Everything is set through environment variables, prefixed `HOLZCLOUD_`. There is
no configuration file: a process with the right environment is the whole setup.

## Variables

| Variable | Default | Description |
|---|---|---|
| `HOLZCLOUD_PORT` | `8080` | HTTP listen port |
| `HOLZCLOUD_LISTEN` | `127.0.0.1` | The address the server binds. Loopback by default, which suits a proxy on the same host; a proxy elsewhere needs `0.0.0.0` (or `::`). The container image sets `0.0.0.0` itself |
| `HOLZCLOUD_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | CIDRs whose `X-Forwarded-For` is believed, and the same list that decides whether a forwarded identity is even read. With single sign-on on, a prefix of length zero (`0.0.0.0/0`, `::/0`) is refused at start-up |
| `HOLZCLOUD_DATA_DIR` | `data` | Directory for the SQLite database, media and uploaded templates |
| `HOLZCLOUD_LOG_LEVEL` | `INFO` | `DEBUG`, `INFO`, `WARN`, `ERROR` |
| `HOLZCLOUD_SECURE` | `false` | Set `true` behind TLS — enables Secure cookies and makes the application send `Strict-Transport-Security` |
| `HOLZCLOUD_HSTS_MAX_AGE` | `604800` | Seconds of the `Strict-Transport-Security` header, sent only with `HOLZCLOUD_SECURE=true`: one week, with no `includeSubDomains` and no `preload`. `0` sends none. A negative or non-numeric value stops the service at start. A proxy that sets its own value overrides this one |
| `HOLZCLOUD_ADMIN_HOST` | unset | The one host name the administration, its sign-in, the OAuth endpoints, `/ai` and the upload links answer on; on any other host they are a plain 404. Unset, they answer on every host and the start log warns once. With OpenID Connect on it must be the host of `HOLZCLOUD_OIDC_REDIRECT_URL`, or the service refuses to start. It separates browser origins and is no hiding place: the sign-in stays the protection. See [Admin host](../deploy/DEPLOY.md#admin-host) |
| `HOLZCLOUD_MAX_TEMPLATE_SIZE` | `10485760` | Largest template archive, in bytes (10 MB) |
| `HOLZCLOUD_MAX_MEDIA_SIZE` | `5242880` | Largest media file, in bytes (5 MB). One upload request may carry 20 times this (or one video, if larger), and a website import 1 GB (or 10 times this, if that is more), see [import and export](import-export.md) |
| `HOLZCLOUD_MAX_VIDEO_SIZE` | `67108864` | Largest video file, in bytes (64 MB) |
| `HOLZCLOUD_MAX_MEGAPIXELS` | `24` | Largest image area decoded for scaled-down versions; the "scale down to 2560 px?" question is only offered for images within it |
| `HOLZCLOUD_MIN_FREE_BYTES` | `536870912` | The free-space floor of the data directory, in bytes (512 MB). Below it `/readyz` reports the service unready, and a public form refuses files once the free space is below the floor plus room for the four largest submissions it may take at once, each twice: in the spool and as the kept copy beside it (about 595 MiB more at the default file limits, about 1107 MiB in all); a message without a file is still taken. The administration's own upload does not read it. A website import is refused when its files would take the free space below the floor. The start-up log line `public form attachments need free space` states the effective figure and the free space at that moment |
| `HOLZCLOUD_ARGON2_MEMORY` | `65536` | Argon2id memory cost in KB (64 MB). Changing it, or `HOLZCLOUD_ARGON2_ITERATIONS`, leaves stored passwords at their old cost until each is changed, and until then the time of a failed sign-in tells an existing address from an unknown one |
| `HOLZCLOUD_ARGON2_ITERATIONS` | `1` | Argon2id time cost |
| `HOLZCLOUD_ARGON2_PARALLELISM` | `2` | Argon2id parallelism |
| `HOLZCLOUD_ARGON2_CONCURRENCY` | `2` | How many password checks may run at once (1 to 64). Each uses `HOLZCLOUD_ARGON2_MEMORY`, so the peak is the product: 2 times 64 MB by default. A check that finds every slot busy waits up to 1.5 seconds (a signed-in person's own action up to 10) and is then answered "busy, try again"; it is never counted as a wrong password. The start-up log line "password checks bounded" states the peak, including older hashes made with a larger memory setting |
| `HOLZCLOUD_ORDER_MAILS_PER_HOUR` | `60` | How many order confirmations one website sends per hour (1 to 10000). An order past it is refused (no order, no stock taken, no mail) and the customer is asked to try again later or contact the shop. Fixed beside it, and not a setting: one address receives at most 3 order confirmations from a website in 24 hours, and an order past that is refused the same way. The other fixed limits of the shop are listed [below the table](#fixed-limits-of-the-shop) |
| `HOLZCLOUD_SMTP_HOST` | — | Mail server. Empty means no mail is sent at all |
| `HOLZCLOUD_SMTP_PORT` | `587` | Port of the mail server |
| `HOLZCLOUD_SMTP_USER` | — | Login name; empty for a relay without authentication |
| `HOLZCLOUD_SMTP_PASSWORD` | — | The password for it |
| `HOLZCLOUD_SMTP_FROM` | — | Sender address. To be set together with `_HOST` |
| `HOLZCLOUD_SMTP_FROM_NAME` | — | Display name of the sender |
| `HOLZCLOUD_SMTP_TLS` | `starttls` | `starttls`, `tls` or `none` |
| `HOLZCLOUD_SECRET_KEY` | — | Encrypts the passwords of the websites' own mail accounts. At least 32 characters (`openssl rand -base64 32`), environment only. Changing it makes the stored passwords unreadable; they have to be entered again |
| `HOLZCLOUD_SSO_ENABLED` | `false` | Accept a sign-in forwarded by a reverse proxy from an identity provider. Off means the whole path is dead code |
| `HOLZCLOUD_SSO_SECRET` | — | The shared secret the proxy sends. Required when SSO is on, at least 32 characters (`openssl rand -hex 32`), environment only, never logged |
| `HOLZCLOUD_SSO_ADMIN_GROUP` | — | The provider group that grants administration. No default on purpose; empty means no group does |
| `HOLZCLOUD_SSO_WEBSITE_GROUPS` | — | Comma-separated `group=websiteID` pairs deciding which websites a group may enter |
| `HOLZCLOUD_SSO_PROVISION` | `false` | Create an account for an identity this installation has never seen |
| `HOLZCLOUD_SSO_DEFAULT_WEBSITE` | — | The website such an account is assigned to. Required whenever provisioning is on, and the service refuses to start without it |
| `HOLZCLOUD_SSO_SIGN_OUT_PATH` | `/outpost.goauthentik.io/sign_out` | Where signing out sends the browser. A path on this server, never a URL |

### Fixed limits of the shop

These are not settings. A network is an IPv4 address or an IPv6 /64, and each
hourly number counts the hour before the request.

| Limit | Number |
|-------|--------|
| Order confirmations one address receives from a website (letter case and a "+tag" make no second address) | 3 in 24 hours |
| Orders one network places | 10 an hour |
| New baskets one network starts | 30 an hour |
| New baskets one website starts, from all networks together | 1000 an hour |
| A basket nobody has changed | deleted after 30 days, by an hourly job |
| An online order nobody paid | after 24 hours the provider is asked and the order is cancelled, its goods back in stock; after 7 days also when the provider cannot be asked |

An order refused for a limit is answered 429 with "try again later or contact
the shop" and stores nothing: no order, no stock taken, no mail. An order that
fails for any reason does not count against the network. A basket that cannot be
started is answered 429 too; a visitor who already has a basket is never
affected. The hourly counts live in memory, so a restart clears them.

Cancelling an order puts its goods back into stock, and so does a failed online
payment. A payment that arrives later brings the order back if the goods are
still there. If they are not, the order stands as new with a notice. Invoice and
prepayment orders never expire. Neither does an order placed before version
0.1.14, and cancelling one changes no stock: what it took was not recorded, so
check the open ones and their stock by hand.

Behind a reverse proxy, `HOLZCLOUD_TRUSTED_PROXIES` must name it, or the limits
per network cannot tell visitors apart. A proxy on a loopback, private or
link-local address that is not listed gets no network limit, so only the limits
per address and per website apply. One on a public address that is not listed
counts as one network, and the whole shop then takes 10 orders and 30 new
baskets an hour.

## Single sign-on

The seven `HOLZCLOUD_SSO_` settings are inert until `HOLZCLOUD_SSO_ENABLED` is
true, and several of them refuse to start the process in a combination that
would be dangerous rather than merely wrong. The reasoning behind each — why the
administration group has no default, why provisioning without a default website
is a refusal and not a warning, and which minimum version of Caddy the
arrangement needs — is in [`deploy/DEPLOY.md`](../deploy/DEPLOY.md), and is not repeated
here.

### OpenID Connect

The second way in through an identity provider, off unless
`HOLZCLOUD_OIDC_ENABLED` is true. The server never contacts the provider; the
provider's public key is read from a file at start-up.

| Variable | Default | Description |
|---|---|---|
| `HOLZCLOUD_OIDC_ENABLED` | `false` | Master switch |
| `HOLZCLOUD_OIDC_NAME` | `OpenID Connect` | What the button on the sign-in form names |
| `HOLZCLOUD_OIDC_ISSUER` | — | Compared exactly with the token's `iss` |
| `HOLZCLOUD_OIDC_AUTHORIZE_URL` | — | The provider's authorization endpoint (https) |
| `HOLZCLOUD_OIDC_CLIENT_ID` | — | Compared with the token's audience |
| `HOLZCLOUD_OIDC_KEY_FILE` | — | The provider's JWKS document or PEM public key (RS256, ES256) |
| `HOLZCLOUD_OIDC_CLIENT_SECRET` | — | Instead of the key file, for HS256; at least 32 characters |
| `HOLZCLOUD_OIDC_REDIRECT_URL` | — | `https://<host>/admin/oidc/callback`, as registered at the provider |
| `HOLZCLOUD_OIDC_SCOPES` | `openid email profile` | Must contain `openid` |
| `HOLZCLOUD_OIDC_USERNAME_CLAIM` | `preferred_username` | The claim that finds the account at its first sign-in; from then on the token's `sub` decides |
| `HOLZCLOUD_OIDC_GROUPS_CLAIM` | `groups` | The claim the groups are read from |

The group, role and provisioning settings of the section above apply to it as
well. Setting it up with Authentik, and what it does differently from forward
authentication, is in [`deploy/DEPLOY.md`](../deploy/DEPLOY.md#single-sign-on-openid-connect).

## E-mail

Sending is off as long as `HOLZCLOUD_SMTP_HOST` and `HOLZCLOUD_SMTP_FROM` are
not both set. Then everything behaves as it did before: an invitation or
password link is shown on screen once and passed on by hand.

With sending on, that link additionally goes out by mail — it is still shown on
screen, because e-mail can be delayed or filtered. If a website has a
notification address under *Settings*, the contact-form plugin reports every new
enquiry there.

This is the only place where this server dials outwards of its own accord, and it
does so to exactly the one server entered here. For a visitor's browser nothing
changes: every resource still comes from this server, and the content security
policy is unchanged. What is sent is plain text, never HTML — tracking pixels and
remotely loaded images have as little business in a mailbox as on a page.

If a website with a shop has no address under *Report orders to*, replies to its
order confirmations arrive at the sender address (the website's own account or
`HOLZCLOUD_SMTP_FROM`), so that mailbox must be read.

The state is shown in the admin under *E-mail*, together with a test send to your
own address.

### A mail account per website

The account above belongs to the installation. A website can have one of its
own, entered in the admin under its settings, *Sending*: server, port,
encryption, login, password, sender address and name. Everything that website
sends — enquiry notifications, the copy to the sender, the shop's order mails —
then goes out through its own account and under its own address, which is what
receivers checking SPF, DKIM and DMARC for the website's domain want to see. A
website without one keeps using the installation's account. Invitations and
password links belong to no website and always use the installation's.

A website's account works even when the installation has none; the
installation's own messages then simply wait.

The password is typed into the admin and therefore has to live in the database.
What lands there is AES-GCM ciphertext, bound to its website; the key is derived
from `HOLZCLOUD_SECRET_KEY`, which stays in the environment like every other
secret here. A backup of the data directory alone opens nothing. Without the
variable a website's account can only be a relay that needs no password, and
the form says so. Change the key and the stored passwords no longer open:
sending through those accounts stops with a message saying exactly that until
the password is entered again.

## The data directory

All runtime data lives in one directory (`data` by default):

```
data/
  holzcloud.sqlite          the database
  holzcloud.sqlite-wal      the write-ahead log
  csrf.key                  CSRF encryption key (32 bytes, generated on first run)
  media/{website_id}/       uploaded media; a file is written under a
                            `.part-` name and renamed when it is complete,
                            and a `.part-` file a stopped run left is
                            removed at the next start
  media-staging/{website_id}/  images waiting for the "scale down?" question;
                            cleared after an hour, not part of the backup
  .upload-spool/            the files of a public form while it is taken in;
                            emptied at every start, not part of the backup
  templates/{slug}/         uploaded template archives, extracted
  plugins/{name}/           installed plugin modules (plugin.json, plugin.wasm,
                            assets/, and LICENSE when the archive carried one)
  sprachen/                 admin translations added at runtime (optional)
  marke/                    the logo
```

`deploy/backup.sh` carries the database (WAL-safely), `csrf.key`, `media/`,
`templates/`, `plugins/`, `sprachen/` and `marke/`; see [deployment](deployment.md).
It leaves out the pre-upgrade snapshots and everything that is not in this
directory: environment settings and `HOLZCLOUD_SECRET_KEY` live in the service's
environment, not here, so keep them with your other server configuration.

Two directories follow the same rule: **what is on disk wins over what is in the
binary.** A template extracted under `templates/` replaces the built-in one of
the same name, and a language file under `sprachen/` replaces the built-in
translation. Neither needs a restart.

## The database

SQLite in WAL mode, with two connection pools:

- **Write pool** — `MaxOpenConns=1`, so `SQLITE_BUSY` cannot happen
- **Read pool** — higher concurrency for queries
- **Pragmas** per connection: `journal_mode=WAL`, `busy_timeout=5000`,
  `foreign_keys=ON`
- **Migrations** run automatically at startup, through goose, from embedded SQL
