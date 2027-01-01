<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Deploying holzcloud-CMS on a linux/amd64 server

This guide covers building, installing, and running holzcloud-CMS on a fresh Debian or Ubuntu server (x86-64). Nothing here assumes a particular host: a small VPS, a bare-metal box, or a node in a cluster all work the same way.

## Prerequisites

On the **server**, you need:

- Debian or Ubuntu (x86-64); any systemd-based Linux works
- A user that may run `sudo`
- A domain name pointed at the server's public IP

Install the tools the steps below use. `apt update` comes first because a fresh
server has no package list yet:

```bash
sudo apt update
sudo apt install -y ca-certificates curl jq sqlite3 rsync psmisc gnupg openssl
```

- `ca-certificates` and `curl`: the Caddy repository and its key are fetched over HTTPS, and the health checks use `curl`
- `jq`: reads the `/readyz` answer in *First Run* and *Health checks*
- `sqlite3`: for looking into the database by hand while recovering
- `rsync`: `backup.sh` and `restore.sh` copy the data directories (media, templates, plugins, language files, logo) with it
- `psmisc`: *Troubleshooting* calls `fuser`, which a minimal image does not have
- `gnupg`: the Caddy repository key is unpacked with `gpg`
- `openssl`: generates the shared secret in the single sign-on section

On your **development machine**, you need:

- Go 1.27.5 or later (the `go` line of `go.mod` names the version)
- `git` and the holzcloud-CMS source code as a git checkout, because the build takes the version from it

**Note:** Go is NOT needed on the server. The binary is built on the development machine and is fully self-contained — all templates, assets, and migrations are embedded.

## Storage

SQLite in WAL mode wants a disk whose fsync is honest. Any ordinary SSD-backed volume qualifies. What matters more than the device is that the data directory lives on a filesystem you can snapshot and back up, and that it is not the same disk your backups land on.

## Build

On your development machine:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=$(git describe --tags --always) -X main.Commit=$(git rev-parse --short HEAD)" ./cmd/holzcloud
```

This produces a single `holzcloud` binary (typically 15-25 MB) for linux/amd64.
The two `-X` flags stamp the version and the commit into it. Without them the
binary calls itself `dev`, `/readyz` cannot tell two builds apart, and the
snapshot the service takes before a migration would be named after `dev`.

## The container image

If you run Kubernetes or Docker rather than systemd, there is an image:

```
ghcr.io/holzcloud/holzcloud-cms:<tag>
```

It is the same binary in a two-stage build on `distroless/static`, so the image
holds the program, the root certificates and nothing else. What it needs from
you:

- **A writable `/data`.** That is where the SQLite file, the media and the
  uploaded templates live. The container runs as uid **65532** (`nonroot`), so
  the mounted volume has to belong to it — in Kubernetes through `fsGroup`.
- **One replica, and `Recreate` rather than `RollingUpdate`.** SQLite tolerates
  many readers and one writer; two pods on one volume are two writers.
- **`HOLZCLOUD_SECURE=true`** behind TLS, so the session cookie carries the
  Secure flag.
- **Nothing for the listen address.** The process binds `127.0.0.1` by default,
  and a published port reaches a process that bound loopback *inside its own
  network namespace* and finds nobody there — the container would start, log
  nothing wrong and answer no request. So the image sets
  `HOLZCLOUD_LISTEN=0.0.0.0` itself, from 1.10 on. Setting it again in a
  deployment does no harm; images before 1.10 listened on every interface.
- **`/healthz`** for both probes. It answers 200 as soon as the database is
  open.

The image is built for linux/amd64 only. `docker run --rm -v holzcloud:/data -p
8080:8080 ghcr.io/holzcloud/holzcloud-cms:<tag>` is enough to try it.

## Transfer to the server

```bash
scp holzcloud user@your-server:
scp -r deploy/ user@your-server:
```

Both land in your home directory on the server (`~/holzcloud` and `~/deploy`),
which only you can write. Root installs from there in the next steps, so do not
use a fixed name under `/tmp` instead: any account on the server can create
that name first and have its own files installed. If `~/deploy` is there from
an earlier attempt, remove it first; `scp -r` puts the copy inside an existing
directory of the same name.

## Install

SSH into the server and run:

```bash
# Create system user (no login shell, no home directory)
sudo useradd -r -s /usr/sbin/nologin holzcloud

# Create directory structure
sudo mkdir -p /opt/holzcloud/data
sudo mkdir -p /opt/holzcloud/backups

# Copy binary
sudo cp ~/holzcloud /opt/holzcloud/holzcloud
sudo chmod 755 /opt/holzcloud/holzcloud

# Copy the whole deploy directory (scripts, units, Caddyfile example)
sudo cp -r ~/deploy /opt/holzcloud/deploy
sudo chmod 755 /opt/holzcloud/deploy/backup.sh /opt/holzcloud/deploy/restore.sh

# Set ownership: the service writes the data directory, and the backup unit,
# which runs as the same user, writes the backups directory
sudo chown -R holzcloud:holzcloud /opt/holzcloud/data /opt/holzcloud/backups
sudo chmod 700 /opt/holzcloud/data /opt/holzcloud/backups
```

Everything the later sections run lives under `/opt/holzcloud/deploy`: the backup
and restore scripts, the backup unit and timer, and `Caddyfile.example`.

## systemd Service

```bash
# Install service file
sudo cp ~/deploy/holzcloud.service /etc/systemd/system/holzcloud.service

# Reload systemd, enable and start
sudo systemctl daemon-reload
sudo systemctl enable holzcloud
sudo systemctl start holzcloud

# Check status
sudo systemctl status holzcloud
```

The service is hardened with security flags (see `holzcloud.service`): the process cannot escalate privileges, cannot write outside its data directory, and runs with restricted system call access.

Beyond that the unit now also restricts the process to IPv4, IPv6 and local sockets (`RestrictAddressFamilies`), filters system calls to `@system-service` minus `@privileged` and `@resources`, drops every capability (port 8080 needs none), hides other processes in `/proc`, protects clock, hostname and kernel log, and creates new files readable by the service user only (`UMask=0077`). `ReadWritePaths` names `/opt/holzcloud/data`: if `HOLZCLOUD_DATA_DIR` points elsewhere, edit that line, or the service cannot write. A port below 1024 needs `CAP_NET_BIND_SERVICE` in `CapabilityBoundingSet` and `AmbientCapabilities`.

An existing installation picks this up only with the new unit file:

```bash
sudo cp ~/deploy/holzcloud.service /etc/systemd/system/holzcloud.service
sudo systemctl daemon-reload && sudo systemctl restart holzcloud
journalctl -u holzcloud -n 50      # a blocked call shows up here as a start failure
systemd-analyze security holzcloud # the exposure score should have dropped
```

An installation made before the data directory was closed to other accounts
takes the new backup unit and closes the directory once. Files that already exist
keep their mode; the directory keeps other accounts away from them.

```bash
sudo cp ~/deploy/holzcloud-backup.service /etc/systemd/system/holzcloud-backup.service
sudo chmod 700 /opt/holzcloud/data
sudo systemctl daemon-reload
```

## Environment Variables

Configure by editing the service file (`sudo systemctl edit holzcloud`) or adding a drop-in:

Every variable is prefixed `HOLZCLOUD_`. A name without the prefix is ignored
without a word — set `DATA_DIR` instead of `HOLZCLOUD_DATA_DIR` and the service
keeps writing to the default directory, which means the root filesystem fills up
while the volume you mounted for data stays empty.

| Variable | Default | Description |
|----------|---------|-------------|
| `HOLZCLOUD_PORT` | `8080` | HTTP listen port |
| `HOLZCLOUD_LISTEN` | `127.0.0.1` | The address the server binds. The process used to listen on every interface; it no longer does. A proxy on the same host — the documented deployment — is covered by the default. A proxy on another machine needs an explicit address here (`0.0.0.0`, or `::` for both families). The container image sets `0.0.0.0` itself |
| `HOLZCLOUD_DATA_DIR` | `data` (relative!) | Database, media, and template storage — set this explicitly |
| `HOLZCLOUD_LOG_LEVEL` | `INFO` | Logging level: `DEBUG`, `INFO`, `WARN`, `ERROR` |
| `HOLZCLOUD_SECURE` | `false` | Secure cookie flag — set `true` behind HTTPS. With it the application also sends `Strict-Transport-Security` itself (next row) |
| `HOLZCLOUD_HSTS_MAX_AGE` | `604800` | Seconds of the `Strict-Transport-Security` header the application sends with `HOLZCLOUD_SECURE=true`; one week, with no `includeSubDomains` and no `preload`. `0` sends none. Never sent without `HOLZCLOUD_SECURE`. A negative or non-numeric value stops the service at start. See [Admin host](#admin-host), the HSTS subsection |
| `HOLZCLOUD_ADMIN_HOST` | unset | The one host name the administration, its sign-in, the OAuth endpoints, the AI address (`/ai`) and the upload links answer on; on any other host they are a plain 404. Unset, they answer on every host, as before, and the start log warns once. With OpenID Connect on, it must be the host of `HOLZCLOUD_OIDC_REDIRECT_URL` or the service refuses to start. See [Admin host](#admin-host) |
| `HOLZCLOUD_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | CIDRs whose `X-Forwarded-For` is believed. Caddy on the same host is covered by the default; a proxy on another machine must be listed here or the login throttle will treat every visitor as one client |
| `HOLZCLOUD_MAX_TEMPLATE_SIZE` | `10485760` | Max template archive size in bytes |
| `HOLZCLOUD_MAX_MEDIA_SIZE` | `5242880` | Max media file size in bytes |
| `HOLZCLOUD_MAX_MEGAPIXELS` | `24` | Pixel budget for the variant pipeline; a byte limit is not a pixel limit |
| `HOLZCLOUD_MIN_FREE_BYTES` | `536870912` | The free-space floor of the data directory, in bytes (512 MB). Below it `/readyz` reports unready, and a public form refuses files once the free space is below the floor plus room for the four largest submissions it may take at once, each twice: in the spool and as the kept copy beside it (about 595 MiB more at the default file limits, about 1107 MiB in all). A message without a file is still taken. The start-up log line `public form attachments need free space` states the effective figure |
| `HOLZCLOUD_ARGON2_MEMORY` | `65536` | Argon2id memory cost in KB. Changing it, or `HOLZCLOUD_ARGON2_ITERATIONS`, leaves every stored password at its old cost until that password is changed; until then a wrong password for an existing address takes a different time than one for an unknown address, which tells the two apart |
| `HOLZCLOUD_ARGON2_ITERATIONS` | `1` | Argon2id time cost |
| `HOLZCLOUD_ARGON2_PARALLELISM` | `2` | Argon2id parallelism |
| `HOLZCLOUD_ARGON2_CONCURRENCY` | `2` | How many password checks may run at once (1 to 64); the peak memory is this times `HOLZCLOUD_ARGON2_MEMORY`. A check finding every slot busy waits up to 1.5 s (a signed-in person's own action up to 10 s), then is answered "busy, try again" and never counted as a wrong password. The start-up log line `password checks bounded` states the peak, including older hashes made with a larger memory setting |
| `HOLZCLOUD_ORDER_MAILS_PER_HOUR` | `60` | How many order confirmations one website sends per hour (1 to 10000). An order past it is refused (no order, no stock taken, no mail) and the customer is asked to try again later or contact the shop. Fixed beside it, and not a setting: one address receives at most 3 order confirmations from a website in 24 hours, and an order past that is refused the same way |

The shop has further limits that are not settings. One network (an IPv4 address,
an IPv6 /64) places at most 10 orders an hour and starts at most 30 new baskets
an hour; a website starts at most 1000 new baskets an hour; and a basket nobody
has changed for 30 days is deleted by an hourly job. A customer who reports
"Your order cannot be taken just now" (in the theme's language) has met one of
the three order limits: the address's 3 confirmations in 24 hours, the network's
10 orders or the website's `HOLZCLOUD_ORDER_MAILS_PER_HOUR`. Nothing was stored.
The log has a Warn line `order refused: a limit is reached` whose `limit` is
`recipient`, `network` or `website`, never the address. A basket that cannot be
started is answered 429 and leaves no such line. The hourly counts are kept in
memory, so a restart clears them. Behind a reverse proxy
`HOLZCLOUD_TRUSTED_PROXIES` must name it: an unlisted proxy on a loopback,
private or link-local address gets no network limit, and one on a public address
counts as one network, so the whole shop shares its 10 orders.

A form that answers "Service Unavailable" or "Too Many Requests" to a submission
with a file means the upload bounds are full, not that something is broken: four
submissions with files are taken at once on the whole server (all websites
share them), two at once from one network (an IPv4 address, an IPv6 /64) and
thirty an hour from one network. The answer carries `Retry-After` and the
visitor can send again shortly. A message without a file is never counted or
refused by these bounds. Behind
a reverse proxy that `HOLZCLOUD_TRUSTED_PROXIES` does not name, the network
bounds do not apply (every visitor would be one address) and only the server's
four do.

An invalid value is no longer silently replaced by the default: the process
reports every bad setting at once and refuses to start. The effective
configuration is written to the log on every start, so `journalctl -u holzcloud`
answers what the service actually resolved.

After changing environment variables:

```bash
sudo systemctl daemon-reload
sudo systemctl restart holzcloud
```

## Caddy (Reverse Proxy + HTTPS)

Caddy automatically obtains and renews TLS certificates via Let's Encrypt.

```bash
# Install Caddy (apt update first: a fresh server has no package list, and
# gnupg is what unpacks the repository key)
sudo apt update
sudo apt install -y debian-keyring debian-archive-keyring apt-transport-https gnupg curl
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | sudo tee /etc/apt/sources.list.d/caddy-stable.list
sudo apt update && sudo apt install -y caddy

# Configure
sudo cp ~/deploy/Caddyfile.example /etc/caddy/Caddyfile
# Edit /etc/caddy/Caddyfile — replace example.com with your domain

sudo systemctl reload caddy
```

For multiple websites, add one domain block per site in the Caddyfile. holzcloud-CMS resolves the correct website by the incoming `Host` header.

**If you intend to use single sign-on, Caddy must be 2.11.2 or newer.**
`caddy version` says which you have, and
[Single sign-on (Authentik forward auth)](#single-sign-on-authentik-forward-auth)
below says what is wrong with the versions before it. Without single
sign-on the version does not matter; any Caddy that still gets security
updates serves this file.

## Single sign-on (Authentik forward auth)

Off unless you switch it on. With `HOLZCLOUD_SSO_ENABLED` unset — the default —
not one line of this path executes and the password login is exactly what it was.

### What it does, and what it does not

Whoever your Authentik has already signed in reaches `/admin` without a second
sign-in. Caddy asks the Authentik outpost who the visitor is, copies the answer
onto the forwarded request as a handful of `X-authentik-…` headers, and adds a
shared secret that says the request really came through your own proxy.
holzcloud-CMS believes that claim only from a trusted peer, only with the right
secret, and it deletes every inbound identity header itself — on every path,
whoever the peer was — before any handler runs. A visitor who writes those
headers by hand is refused, and gets the ordinary login form.

**The password path is untouched, and it is the way back in when the identity
provider is down.** The login form, the throttle, two-factor, the recovery codes
and `holzcloud user 2fa disable` all behave exactly as they did. If the identity
provider is unreachable and nobody can sign in, see [Locked out of an
administrator account](#locked-out-of-an-administrator-account) further down;
that route needs shell access on this machine and nothing else.

### The settings

All seven are read only when `HOLZCLOUD_SSO_ENABLED` is true, and an invalid
combination stops the process at start-up rather than at the first sign-in.

| Variable | Default | Description |
|----------|---------|-------------|
| `HOLZCLOUD_SSO_ENABLED` | `false` | The master switch. False means the whole path is dead code |
| `HOLZCLOUD_SSO_SECRET` | — | The shared secret the proxy sends in `X-Holzcloud-Proxy-Secret`. Environment only, never in the database and never in the log. Switched on without one, or with fewer than 32 characters, the service refuses to start. Generate one with `openssl rand -hex 32` |
| `HOLZCLOUD_SSO_ADMIN_GROUP` | — | The identity provider group that grants administration. See below |
| `HOLZCLOUD_SSO_WEBSITE_GROUPS` | — | Comma-separated `group=websiteID` pairs. A group not listed here grants no website. Ids and not names, because `websites` has no slug column and a rename would silently unassign everybody. Every id is checked against the database at start-up, and an id that names no website stops the service |
| `HOLZCLOUD_SSO_PROVISION` | `false` | Create an account for an identity the provider vouches for but this installation has never seen. See below |
| `HOLZCLOUD_SSO_DEFAULT_WEBSITE` | — | The website a newly created account is assigned to. Required whenever provisioning is on, and checked against the database at start-up |
| `HOLZCLOUD_SSO_SIGN_OUT_PATH` | `/outpost.goauthentik.io/sign_out` | Where the sign-out button sends the browser. A path on this server, never a URL — validated at start-up as exactly one leading slash |

**`HOLZCLOUD_SSO_ADMIN_GROUP` has no default, deliberately.** An empty value is a
legal configuration and means that no group grants administration. A default
group name would be a group name somebody at the identity provider can create.

**`HOLZCLOUD_TRUSTED_PROXIES` may not trust every address while single sign-on is
on.** With it on, the trusted proxies are the first layer: they alone decide
whether an identity header is believed at all. A prefix like `0.0.0.0/0` or
`::/0` would leave the shared secret as the only check, and the service refuses
to start with one. In a container setup, name the proxy's own network rather than
everything.

**`HOLZCLOUD_SSO_PROVISION` and `HOLZCLOUD_SSO_DEFAULT_WEBSITE` belong together,
and the service refuses to start with the first set and the second missing.**
This is the most important paragraph in this section. holzcloud-CMS expresses "this
person may enter every website" as *no website assignment at all* — see
[Rights per person](../docs/security.md#rights-per-person). That reading is
correct for an account you created by hand, and it inverts under provisioning: a
freshly created account has no assignment *by construction*, so without a
default website the first stranger who authenticates at your identity provider
would get editor access to every website in the installation. The refusal is
what stops that, and it is loud at start-up rather than quiet at the first
sign-in. For the same reason, when `HOLZCLOUD_SSO_WEBSITE_GROUPS` **is** set
and an existing account's groups match none of the pairs in it, that sign-in is
refused rather than written back as an empty assignment — removing somebody's
last website group must take access away, not grant everything. With
`HOLZCLOUD_SSO_WEBSITE_GROUPS` unset the website half does not run at all, which
is the difference between a setting that grants to nobody and a setting that
does not decide.

**An account is linked to one identity, and an address is never enough.** A
sign-in reaches the account linked to its `X-authentik-username`. It does not
reach an account because the identity arrives with that account's address: an
address is something your identity provider emits, and in many setups something
a person can change about themselves. Until this was fixed, whoever could make
the identity provider emit an administrator's address signed in as that
administrator.

An account created by provisioning is linked to the identity it was created for.
An account you create by hand is not reachable through single sign-on until you
link it:

```bash
holzcloud user sso -email ada@example.com -username ada
```

`-unlink` removes the link. An identity whose username is linked to nothing but
whose address belongs to an account is refused — with provisioning on as well —
rather than linked on first sight, because otherwise whoever signs in first on
the day you switch this on decides which account is whose.

Group membership is re-read on **every request** a single sign-on session makes,
not only when it signs in. Taking a group away at the identity provider takes the
access away here at that person's next click, not at the next sign-in, which for
somebody who keeps working would be the session expiring a day later. When the identity provider
vouches for a *different* person on the same browser, the session ends and that
person is signed in instead. When single sign-on is switched off, every session
it established ends at its next request; sessions made with a password are not
touched either way.

### The minimum Caddy version is 2.11.2

`caddy version` tells you what you have. Anything from **2.10.0 through 2.11.1**
is affected by **CVE-2026-30851** (GHSA-7r4p-vjf4-gxv4), and it is worth
understanding rather than upgrading past: `forward_auth … { copy_headers X-Foo }`
generated a *conditional set* of `X-Foo` and **no delete** of the client's own
inbound `X-Foo`. Whenever the outpost answers 200 without emitting that header —
an anonymous route, an account with no e-mail address, any header Authentik chose
not to send — the visitor's own value was forwarded to the backend verbatim. The
defect had been latent since November 2024, so it is in the Caddy a lot of
servers currently have from the stable apt repository.

The shipped `deploy/Caddyfile.example` **deletes each copied header explicitly**,
in both the hyphenated and the underscored spelling, before `forward_auth` is
asked anything. A correct Caddyfile is therefore not something you have to
derive. The underscored spelling matters on a *fixed* Caddy too: Go treats
`X-authentik-email` and `X_authentik_email` as two different headers, and the
fix's own delete covers only the canonical hyphenated name (measured against
Caddy 2.11.4 with `caddy adapt`). That is the companion advisory
GHSA-f59h-q822-g45g / CVE-2026-52845.

holzcloud-CMS strips all of these again itself regardless — and it matters to be
exact about what that does and does not cover. It keeps every identity header
away from a visitor who reaches this service directly, and away from any
spelling Caddy did not canonicalise. It does **not** protect against a Caddy that
forwards the visitor's own `X-authentik-email` under the canonical name: by the
time the request arrives here it comes from the trusted proxy with the right
secret, and a forwarded value looks exactly like one the outpost sent. A header
that arrives with **two** values is refused outright, because that is the shape a
proxy leaves when it appends instead of replacing. A single forwarded value
cannot be told apart. **Against that case the Caddy version and the delete lines
are the only defence**, which is why checking them below is a requirement and not
background.

### The shared secret lives in two environments

The same value has to reach two processes: holzcloud-CMS reads it as
`HOLZCLOUD_SSO_SECRET`, and Caddy sends it as `{env.HOLZCLOUD_SSO_SECRET}`.
Neither the Caddyfile nor a unit file is the place for it — both are files people
copy, paste and commit. Put it in one file only root can read, and hand that file
to both services:

```bash
sudo install -m 0600 -o root -g root /dev/null /etc/holzcloud-sso.env
echo "HOLZCLOUD_SSO_SECRET=$(openssl rand -hex 32)" | sudo tee /etc/holzcloud-sso.env >/dev/null
sudo systemctl edit holzcloud   # [Service]  EnvironmentFile=/etc/holzcloud-sso.env
sudo systemctl edit caddy       # [Service]  EnvironmentFile=/etc/holzcloud-sso.env
sudo systemctl restart holzcloud caddy
```

systemd reads an `EnvironmentFile` itself, before it starts the service as its
own user, so the file can stay `0600 root:root`. The environment of a running
process does not change: after changing the secret, restart **both** services.
holzcloud-CMS refuses to start with a secret shorter than 32 characters.

### Two things you verify once, against your own instance

Neither can be looked up from here, and neither is a claim this project makes
about your setup. Both are checks you run once, when you first wire it up.

1. **That your Authentik really emits `X-authentik-username`, with the value you
   expect.** The identity is pinned to the username and deliberately *not* to
   `X-authentik-uid`: `-uid` carries the OIDC subject, whose shape depends on the
   provider's **Subject mode** and defaults to a hashed identifier. Read the
   header your outpost actually sends — Authentik's own provider preview, or a
   temporary `respond {header.X-authentik-username}` route in Caddy, will show
   it. Renaming a user at the identity provider **unlinks them here**: the new
   username is linked to no account, so that person cannot sign in until you
   link it again with `holzcloud user sso` (below). With provisioning on they are
   refused too, because their address already belongs to the old account.

   The other side of that: forward authentication sends no subject this program
   reads, so whoever is given a linked username at the provider gets the account.
   Unlink an account (`holzcloud user sso -email … -unlink`) before its username
   is given to somebody else. An OpenID Connect sign-in is checked against the
   `sub` as well; see [Which account a person is](#which-account-a-person-is).

2. **That your Caddy is 2.11.2 or newer, and that the configuration it generates
   really carries a delete per copied header.** The version alone is not the
   check; the generated configuration is:

   ```bash
   caddy version
   caddy adapt --config /etc/caddy/Caddyfile 2>/dev/null \
     | grep -o '"delete":\[[^]]*\]'
   ```

   You should see one entry per copied header in the hyphenated spelling from
   the shipped example, one in the underscored spelling, and — on 2.11.2 and
   newer — Caddy's own canonical delete beside them.

### Three things single sign-on does not do yet

Named here so they are not discovered in an emergency.

One of them was fixed in 2.2 and has left this list: **signing out** now reaches
the identity provider for any account it could sign in again, whichever way that
session began — the button used to leave a password session on an SSO
installation to be signed straight back in on the next click.

**An account that came in only through single sign-on has no password it knows.**
Provisioning stores the hash of a random value nobody learns. These actions ask
for the password again before they run, and such an account cannot answer:
deleting or importing a website; creating, changing or deleting a user, issuing
somebody an access link, setting somebody else's password and ending somebody's
sessions; creating an AI key or connecting an assistant; uploading, enabling or
removing a plugin; uploading a template; clearing the activity log; and, for the
account's own second factor, switching it off, renewing the recovery codes,
opening the setup screen while a confirmed factor exists, or replacing a
confirmed one with a new device.

Setting up a *first* second factor is the one exception. The setup screen asks
for the password, unless both are true: the account was created by single sign-on
and nobody has set a password for it since, and the session came through the
identity provider. An account you made yourself and linked with `holzcloud user
sso` has a password and is asked in either kind of session. So is every account
that existed before version 0.1.14, the provisioned ones included, because
nothing recorded which of them had been given a password: set one with
`holzcloud user passwd` before such an account sets up a second factor.

If every administrator came in that way, set a password for one of them from the
server:

```bash
echo -n 'a new password' | sudo -u holzcloud HOLZCLOUD_DATA_DIR=/opt/holzcloud/data \
  /opt/holzcloud/holzcloud user passwd -email ada@example.com
```

**An account this server created for an identity outlives that identity.**
Remove the person at the identity provider and the row here stays, with its
rights, reachable by anybody who can set a password on it. Nothing tells this
server that an identity is gone — it only ever hears about identities that
arrive. Delete such an account under *Users* the way you delete any other.

Still true, and no longer a surprise: **the next sign-in through the identity
provider rewrites a website assignment made by hand.** With
`HOLZCLOUD_SSO_WEBSITE_GROUPS` set, the groups decide, at every request. Taking
a website away from such an account in the user form lasts until its next click;
take the group away at the identity provider instead. Since 2.2 the user form
says this on the screen, beside the ticks.

### The acceptance test, and the answer that is not a pass

One command, run **from a second machine**, over IPv4 **and** over IPv6:

```bash
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' \
  -H 'X-authentik-email: stranger@example.com' \
  http://<server>:8080/admin/
```

The expected answer is `303` with a redirect to `…/admin/login` — **a login
form, not a dashboard.** A stranger who writes the header themselves is nobody.

**`Connection refused` is not a pass.** It means the port is not reachable from
where you are standing, which is the default and is good, but it proves the
*listener* and says nothing whatever about whether a header is believed. To
actually test the header the port has to answer: set `HOLZCLOUD_LISTEN=0.0.0.0`
temporarily, restart, run the command from the other machine over both address
families, and then put the setting back. A test that cannot fail is not a test.

### E-mail addresses above plain ASCII are refused

An identity whose e-mail address contains any character above plain ASCII is
refused at sign-in, and the person falls through to the password form. The
reason is in the schema: `users.email` is unique under SQLite's
`COLLATE NOCASE`, which folds ASCII and nothing else. `Müller@example.com` and
`müller@example.com` are therefore two rows and would become two accounts — and
if one of them is an administrator, two administrators. Refusing is the only
answer that does not guess which one was meant. Give such a person an ASCII
address at the identity provider, or create the account here by hand.

### The second factor is whatever your Authentik enforces

An Authentik session satisfies this installation's two-step requirement
unconditionally. **So this installation's second factor is the one your identity
provider asks for.** If your Authentik is satisfied by a password alone, then
every administrator who signs in through it has a single factor, and the
compulsory TOTP that holzcloud-CMS requires of administrators on the password path
does not apply to them.

That is a deliberate decision and not an oversight — asking for a second factor
twice is how people are trained to click past them — but it moves the guarantee
onto your identity provider, and it is your job to put an authenticator or a
passkey stage in front of the holzcloud-CMS application in Authentik. The same
dependency is stated inside the admin, on *My account* and on the user list, so
whoever administers the installation reads it there without opening this file.

## Single sign-on (OpenID Connect)

The second way to sign in through an identity provider, beside forward
authentication above, and the simpler one to set up: no outpost, no Caddy
configuration, no shared secret. The sign-in form gets a second button,
*Sign in with Authentik* (or whatever `HOLZCLOUD_OIDC_NAME` says), and the
password form stays exactly as it is — it is the way back in when the provider
is down.

It works with Authentik, Keycloak, Zitadel and any other provider that speaks
OpenID Connect, with one condition that is this program's and not the
provider's: **this server never talks to the provider.** Not at sign-in, not to
fetch keys, not ever. The provider hands the browser a signed ID token and the
browser posts it back (`response_type=id_token`, `response_mode=form_post`);
the server checks the signature with a key you put on disk once. So the
provider has to allow that flow for the application — most do by default — and
when it rotates its signing key, you replace the file. Until you do, sign-ins
through the provider are refused and the password form still works.

### Authentik, step by step

1. **Applications → Providers → Create → OAuth2/OpenID Provider.**
   Client type *Confidential*. Redirect URI, strict:
   `https://cms.example.org/admin/oidc/callback`. **Signing key:** pick a
   certificate (the self-signed one Authentik ships is fine). That makes the
   tokens RS256, which is what you want.
2. **Applications → Applications → Create**, with that provider. Bind the users
   or groups that may enter.
3. **Download the signing key once**, from your own machine:

   ```bash
   curl -fsS https://auth.example.org/application/o/<slug>/jwks/ \
     | sudo tee /opt/holzcloud/oidc-keys.json >/dev/null
   sudo chown holzcloud: /opt/holzcloud/oidc-keys.json
   ```

   This is the step that replaces a runtime request: the file is read when
   the process starts, and nothing is fetched afterwards.
4. **The environment**, in the systemd unit or its environment file:

   ```bash
   HOLZCLOUD_OIDC_ENABLED=true
   HOLZCLOUD_OIDC_NAME=Authentik
   HOLZCLOUD_OIDC_ISSUER=https://auth.example.org/application/o/<slug>/
   HOLZCLOUD_OIDC_AUTHORIZE_URL=https://auth.example.org/application/o/authorize/
   HOLZCLOUD_OIDC_CLIENT_ID=<the client ID Authentik shows>
   HOLZCLOUD_OIDC_KEY_FILE=/opt/holzcloud/oidc-keys.json
   HOLZCLOUD_OIDC_REDIRECT_URL=https://cms.example.org/admin/oidc/callback
   ```

   The issuer is compared character for character, trailing slash included —
   copy it from the provider's overview page (*OpenID Configuration Issuer*).
5. Restart. The start-up log names `oidc_enabled`, the issuer and the number
   of keys it read; a key file it cannot use stops the process with the reason.

If you left the signing key empty in step 1, Authentik signs with the client
secret instead (HS256). That works too — set `HOLZCLOUD_OIDC_CLIENT_SECRET`
instead of `HOLZCLOUD_OIDC_KEY_FILE`, never both — but whoever knows that
secret can then sign in as anybody, so it has to be treated like a password,
and it is compared nowhere but in this process's environment.

### Groups, roles and new accounts

The same four settings forward authentication uses, meaning the same thing:
`HOLZCLOUD_SSO_ADMIN_GROUP`, `HOLZCLOUD_SSO_WEBSITE_GROUPS`,
`HOLZCLOUD_SSO_PROVISION` and `HOLZCLOUD_SSO_DEFAULT_WEBSITE`. They describe what
your provider's groups mean here, and that does not depend on how the groups
arrived. The groups come from the `groups` claim, which Authentik sends in the
`profile` scope; `HOLZCLOUD_OIDC_GROUPS_CLAIM` names another.

### Which account a person is

The first sign-in of an account is found by the `preferred_username` claim — the
Authentik username, the one you link with `holzcloud user sso`. So an account
already linked for forward authentication is the same account here.
`HOLZCLOUD_OIDC_USERNAME_CLAIM` names another claim for a provider that has no
usernames.

From then on the token's `iss` and `sub` decide. This program remembers both at
that first sign-in and asks for them every time after:

- A rename at the provider changes nothing here: the person still gets their
  account.
- Nobody gets an account by taking over its username. Such a sign-in is refused
  with the reason `subject_mismatch` in the server log and the activity log.
- After the update to the version that does this, each account's first sign-in
  decides. Ask your administrators to sign in once, soon.

**Set the provider's Subject mode to something a person cannot influence.**
Authentik's default, *the user's hashed ID*, is right, and so are the ID and the
UUID. Never the username, the e-mail address or the UPN: whoever can change those
can take over the value.

**Changing how the provider makes that pair locks everybody out of this way in.**
That is: another Subject mode, another application slug (it is part of the issuer
address), another issuer address, or another provider. Every sign-in is then
refused with `subject_mismatch` until you let this program forget what it
remembered — for every account:

```bash
sudo -u holzcloud HOLZCLOUD_DATA_DIR=/opt/holzcloud/data \
  /opt/holzcloud/holzcloud user sso -all -reset-subject
```

or for one:

```bash
sudo -u holzcloud HOLZCLOUD_DATA_DIR=/opt/holzcloud/data \
  /opt/holzcloud/holzcloud user sso -email ada@example.com -reset-subject
```

The links by username stay, and the password form works meanwhile. Until the next
sign-in after a reset the username alone decides again, so sign in right after the
change. To move an identity to another account, unlink the old one first
(`holzcloud user sso -email … -unlink`), then link the new one.

### What is different from forward authentication

- **Rights are read at the sign-in, not on every click.** A forward-auth
  session is re-checked against the provider on every request; an OpenID
  Connect session has nothing arriving on later requests to re-check. A group
  removed at the provider takes effect at the person's next sign-in, and a
  session lasts at most a day (four hours idle). To take somebody's access away
  at once, end their sessions under *Users*.
- **Signing out here does not sign out at the provider.** The next click on
  *Sign in with Authentik* signs the person straight back in, without a
  password, while their Authentik session lasts.
- **The second factor is the provider's**, exactly as for forward
  authentication: see the section above. Put an authenticator or passkey stage
  in front of the application in Authentik.
- **Switching it off ends every session it made**, for the same reason.

### How it was tested

Against a stand-in provider on another origin, in a real browser — the post
back is cross-site, which is the part a unit test cannot show — and with the
token checks covered on their own (`internal/oidc`). What a stand-in cannot
prove is your Authentik's configuration: sign in once with a test account
before you rely on it.

## Admin host

`HOLZCLOUD_ADMIN_HOST` names the one host the administration answers on. The
administration and its sign-in (`/admin`), the OAuth endpoints (`/oauth/…` and
`/.well-known/oauth-…`), the AI address (`/ai`) and the upload links
(`/ai/upload/…`) are then answered on that host only; on any other host, a
website's own domain included, they are a plain 404 with no cookie. The
probes (`/healthz`, `/readyz`), `/assets/`, `/media/`, `/t/`, `/plugin-assets/` and
the public sites answer on every host. On a host of its own, `GET /` is a
redirect to `/admin/`.

Unset, nothing changes: they answer on every host, and the service logs one
warning, naming the variable, at every start; the administrator's dashboard
carries the same notice with the line to set.

**What it is, and what it is not.** It separates browser origins: a script on
a website's domain can no longer reach the administration's cookies or pages,
because they live on another host. It is not a hiding place. Any client can
send any `Host` header, so a request that names the admin host reaches the
sign-in whoever sends it. The sign-in, its throttles and the second factor stay
the protection.

### Step 1: set the host you already use

Set the host you sign in on today. Doing this cannot lock anybody out: it is
the address already in use, and every website keeps its own domain.

With OpenID Connect (`HOLZCLOUD_OIDC_ENABLED=true`) compare first. The value
**must be the host of `HOLZCLOUD_OIDC_REDIRECT_URL`**; any other value stops the
whole service at start, because the provider would send the browser back to a
host where the administration does not answer. Read both before you change
anything:

```bash
systemctl show holzcloud -p Environment | tr ' ' '\n' | grep -E 'HOLZCLOUD_(OIDC_(ENABLED|REDIRECT_URL)|ADMIN_HOST)'
```

If the host you sign in on differs from the redirect URL's host, open the
administration on the redirect URL's host, sign in there, and use that host.
Then:

```bash
sudo systemctl edit holzcloud
# in the editor, add:
#   [Service]
#   Environment=HOLZCLOUD_ADMIN_HOST=admin.example.com
sudo systemctl restart holzcloud
journalctl -u holzcloud -n 50 | grep -E 'admin_host|HOLZCLOUD_ADMIN_HOST'
```

The log line `configuration loaded` now carries `admin_host`, and the warning is
gone. A host that is also a website's domain keeps the administration and that
website on one origin; a name of its own is the stronger setting.

On a fresh installation, with the variable preset, open `/admin/setup` on the
admin host: on every other host it is a 404.

### Step 2 (optional): a name of its own

1. **DNS.** Add a record for the new name, for example `admin.example.com`,
   pointing at the server.
2. **Caddy.** Add a block for it that imports `holzcloud` (or `holzcloud-sso`,
   below). `deploy/Caddyfile.example` carries a commented block. The reverse
   proxy has to pass the `Host` header through unchanged: Caddy does; with
   nginx set `proxy_set_header Host $host;` explicitly (not verified here,
   check it against your own proxy).
3. **With single sign-on through Authentik forward auth**, the `holzcloud-sso`
   snippet, with its `/outpost.goauthentik.io/` route and `forward_auth`,
   belongs on the admin host's block, and the website blocks import `holzcloud`
   instead. The outpost routes have to be on the host the administration is on.
4. **With OpenID Connect**, change `HOLZCLOUD_OIDC_REDIRECT_URL` and the
   redirect URI registered at the provider to the new host **together** with
   `HOLZCLOUD_ADMIN_HOST`: the service refuses to start when they disagree.
   With Authentik, check on the real server that the provider's external host
   is the new name (not verified here).
5. Set `HOLZCLOUD_ADMIN_HOST` to the new name as in step 1 and restart.

Afterwards:

- **Sign in once again** on the new host: cookies are host-only, so the old
  session does not travel.
- Invitation and password-reset links issued under the old host stop working
  and are issued again.
- **AI assistants (MCP):** change the address to `https://<admin host>/ai`. A
  pasted key keeps working at the new address; an OAuth connection agrees once
  more, because nothing stored is bound to a host.

### Break-glass: back to every host

Remove the `Environment=HOLZCLOUD_ADMIN_HOST=…` line (or the whole drop-in with
`sudo systemctl revert holzcloud`) and restart:

```bash
sudo systemctl edit holzcloud     # delete the line, save
sudo systemctl restart holzcloud
```

The administration then answers on every host again. When it refuses a request,
the journal says which host asked and which one is configured (`asking_host`,
`admin_host`), once per host.

### HSTS

With `HOLZCLOUD_SECURE=true` the application sends
`Strict-Transport-Security: max-age=604800` on every response itself: one week,
with no `includeSubDomains` and no `preload`, because it cannot know which
subdomains you serve. `HOLZCLOUD_HSTS_MAX_AGE` sets the seconds; `0` sends none.

`deploy/Caddyfile.example` no longer sets the header. **An existing Caddyfile
that still sets it keeps overriding the application's value** (Caddy applies the
whole `header` block, which deletes `Server`, after the response): remove that
line to let the application's value through, then `sudo caddy validate --config
/etc/caddy/Caddyfile` and `sudo systemctl reload caddy`. A browser that stored
the old one-year policy with subdomains keeps it until it sees the new header on
that host (not verified here).

## First Run

1. Ensure the service is running and healthy. The `curl` waits by itself for the
   start (`--retry-connrefused`), and the answer should read `"status": "ok"` and
   `"integrity": "ok"`, with the version and commit you built:

   ```bash
   sudo systemctl status holzcloud
   curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz | jq '{status, version, commit, integrity}'
   ```

2. Visit `https://your-domain/admin` in your browser, and go through the TLS
   proxy from the *Caddy* section. The shipped unit sets `HOLZCLOUD_SECURE=true`,
   which makes the session cookie Secure and has the forms accept a post only as
   if it had arrived over TLS: a form posted to port 8080 over plain HTTP is
   answered `403 Forbidden - CSRF validation failed`, so the admin does not work
   that way.
3. Create your initial admin account through the setup form. **The setup form is
   open to whoever reaches it first, until an account exists**, so do this
   before you let anyone know the domain. Afterwards `/admin/setup` answers 404.
   With `HOLZCLOUD_ADMIN_HOST` preset, open `/admin/setup` on that host; see
   [Admin host](#admin-host).
4. Your first request after the login leads to the two-factor enrolment
   (`/admin/2fa/einrichten`). It first asks for your password again, then shows
   the code. It is compulsory for administrators: scan the code with an
   authenticator app and keep the recovery codes. If you lose both, see
   [Locked out of an administrator account](#locked-out-of-an-administrator-account).
5. Start adding websites, pages, and content

## Backups

`backup.sh` writes a timestamped directory containing:

- the database (`holzcloud.sqlite`), a consistent snapshot taken by the binary
  itself via `VACUUM INTO` and **verified with an integrity check** before it
  counts as a backup — an unverified copy is how a corrupted database quietly
  replaces every good snapshot you have;
- `csrf.key`;
- `media`, the uploaded files;
- `templates`, the uploaded templates;
- `plugins`, the installed plugin modules and files (the database keeps only
  their manifest and hash, so without this directory every plugin comes back
  enabled and not running);
- `sprachen`, the language files you added;
- `marke`, the logo;
- `SHA256SUMS`, the SHA-256 checksum of every other regular file of the backup
  (the database snapshot, `csrf.key` and every file of the five directories). It
  is written before the `MANIFEST`, which names it in the line
  `checksums=SHA256SUMS`, and `restore.sh` checks it before it touches anything.
  A checksum catches rot and accidental damage, not tampering: whoever can write
  the backup directory can rewrite the files and their checksums alike;
- a `MANIFEST` naming the version and the host it came from. It is written
  last, so a directory without one is a backup that was interrupted, and
  `restore.sh` refuses it.

**What a backup does not hold.** The pre-upgrade snapshots in the data directory
(old-schema copies, see *Updating*) and everything outside the data directory,
which you keep where you keep your other server configuration: the unit file and
its drop-ins in `/etc/systemd/system`, environment files, `HOLZCLOUD_SECRET_KEY`
if you set it (without it the stored mail-account passwords of the websites
cannot be opened after a restore, see `docs/configuration.md`), the `Caddyfile`
and the proxy's certificate state.

**The pair is not atomic.** The database snapshot is taken first and the files
are copied afterwards, with the site running. A file uploaded in between is in
the backup although the database does not know it yet, which is harmless. A file
deleted in between can leave a database row whose file the backup lacks. Back up
when the site is quiet if that matters. `restore.sh` reports such a row: it names
every file the database expects and the backup lacks (see *Restore from a backup*).

**A night that goes wrong.** A file that vanishes while it is copied (deleted
in the admin at that moment) is copied once more; if it vanishes again, the night
ends with status 24 and leaves no backup. A night that fails before its `MANIFEST`
is written removes the directory it made, and nothing else; if even that fails,
the journal says so and names the directory to remove by hand. When the retention
step cannot remove an old directory, the journal of `holzcloud-backup.service`
shows `ERROR: retention could not remove` with the directory (or
`ERROR: retention could not list` the backup root). The new backup is complete
then and has already been copied off the box (the off-site copy runs before
retention), and the night ends with status 40:
`systemctl show holzcloud-backup.service -p Result -p ExecMainStatus` gives
`exit-code` and `40`. Remove the old directory by hand. A failed off-site copy
does not skip retention; the night then ends with the status of the copy and the
line `ERROR: the off-site copy to … failed`, and a retention line, if any, is in
the journal as well.

`backup.sh` refuses to start when less than `MIN_FREE_MB` (default 1024) is free
at the backup directory. That floor does not grow with your data: set
`MIN_FREE_MB` to more than the data directory holds, or a backup can run out of
space halfway. `MIN_FREE_MB` and `RETENTION_DAYS` take a whole number (megabytes,
days); any other value (`30d`, `1G`, a trailing space) ends the night at once with
status 2 and an `ERROR` line that names the setting, instead of skipping the step.

The timer's hardened service has been run through its timer in a test container
(`deploy/test/run.sh backup-chain`). The checksum file, the report of a missing
file and the retention message are held by `deploy/test/backup-robust.sh` and
`deploy/test/restore-robust.sh`.

Enable the timer instead of a cron entry, so `systemctl list-timers` shows
whether backups are actually running:

```bash
sudo cp /opt/holzcloud/deploy/holzcloud-backup.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now holzcloud-backup.timer
systemctl list-timers holzcloud-backup.timer

# Manual run
sudo -u holzcloud /opt/holzcloud/deploy/backup.sh /opt/holzcloud/backups
```

Retention defaults to 30 days (`RETENTION_DAYS`). It removes only directories named like a backup
(`YYYYMMDD-HHMMSS`); anything else in the backup root, such as the `lost+found`
of a backup disk, is left alone. Set `REMOTE_TARGET` in
`holzcloud-backup.service` to rsync the whole backup root off the box — a backup
on the same disk does not survive the disk failure it exists for, and a backup
that has never left the machine is not yet a backup.

**Where the credentials for `REMOTE_TARGET` live.** The copy is `rsync` over
`ssh`, run by the unit with no terminal, so it needs an ssh client
(`openssh-client`; the `rsync` package only suggests it) and a key that works
without a passphrase and a `known_hosts` entry for the remote host. The service
user `holzcloud` has no home directory, and `ProtectHome=true` hides `/home`
from the service even if you create one: a key in `/home/holzcloud/.ssh` works
from your shell and fails in the unit with `Host key verification failed` and
exit status 255. Keep the files outside `/home` and name them in the system-wide
ssh configuration; the unit stays as it is. Measured with the shipped unit and
`REMOTE_TARGET=offsite@nas:/backups/holzcloud`:

```bash
sudo install -d -o holzcloud -g holzcloud -m 700 /opt/holzcloud/offsite-ssh
sudo -u holzcloud ssh-keygen -q -t ed25519 -N '' -C holzcloud-backup -f /opt/holzcloud/offsite-ssh/id_ed25519
# Add id_ed25519.pub to ~/.ssh/authorized_keys of the account on the remote host,
# then record its host key and compare the fingerprint with the remote host's by hand:
sudo -u holzcloud sh -c 'ssh-keyscan -t ed25519 nas > /opt/holzcloud/offsite-ssh/known_hosts'
ssh-keygen -lf /opt/holzcloud/offsite-ssh/known_hosts
```

and in `/etc/ssh/ssh_config.d/holzcloud-backup.conf` (Debian and Ubuntu read that
directory; `Host` is the host name exactly as `REMOTE_TARGET` spells it):

```
Host nas
    User offsite
    IdentityFile /opt/holzcloud/offsite-ssh/id_ed25519
    UserKnownHostsFile /opt/holzcloud/offsite-ssh/known_hosts
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    BatchMode yes
```

A copy that fails ends the run with a non-zero status (255 when ssh fails;
`systemctl show holzcloud-backup.service -p Result` says `exit-code`) and no
`=== Backup complete` line in the journal, but the new backup directory is
already on the box. The copy mirrors the whole backup root with `rsync --delete`: what the
box prunes or loses, the remote copy loses at the next run.

Keep the journal bounded while you are here:

```
# /etc/systemd/journald.conf
SystemMaxUse=200M
```

**Security note:** Backup directories are created with `700` permissions because
they contain the database, which includes password hashes, and the CSRF key.

## Updating

holzcloud-CMS is beta software: until 1.0, an update may change or remove
features, settings and the template contract without a transition period.
**Back up first** (see *Backups* above) and read the release's entry in
`CHANGELOG.md` before you replace the binary.

Three steps, in this order.

**1. Keep what you have, and back up with the OLD binary.** The update overwrites
`/opt/holzcloud/holzcloud`, the only copy of the version that is running, so copy
it aside first as `/opt/holzcloud/holzcloud.prev` and write down its version. Take
the backup now, while the OLD binary is still in place:

```bash
sudo cp -p /opt/holzcloud/holzcloud /opt/holzcloud/holzcloud.prev
/opt/holzcloud/holzcloud version
sudo -u holzcloud /opt/holzcloud/deploy/backup.sh /opt/holzcloud/backups
```

The order matters. Every `holzcloud` subcommand that opens the database (`user list`,
`check`, `backup`, `migrate status`) applies pending migrations on the way, so a
backup made by the new binary is made after the schema has already changed. From
0.1.5 such a subcommand first writes the same pre-upgrade snapshot as the service
(see below), and prints the line `pre-upgrade snapshot written` on your terminal
instead of the journal; a binary from before 0.1.5 writes none.

**2. Replace: build, transfer, stop, copy, start.** The first three lines run on
your development machine, the last four on the server:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=$(git describe --tags --always) -X main.Commit=$(git rev-parse --short HEAD)" ./cmd/holzcloud
scp holzcloud user@your-server:
scp deploy/backup.sh deploy/restore.sh user@your-server:
sudo systemctl stop holzcloud
sudo cp ~/holzcloud /opt/holzcloud/holzcloud
sudo install -m 755 -o root -g root ~/backup.sh ~/restore.sh /opt/holzcloud/deploy/
sudo systemctl start holzcloud
```

*Install* copied `backup.sh` and `restore.sh` once, and an update without the
`install` line keeps the old ones, which write no checksum file and stay silent
about a failed retention. The files travel through your home directory on the
server, as at *Transfer to the server*, and never through a fixed name under
`/tmp`: `restore.sh` runs as root, and any account on the server could create
such a name first and have its own script installed. Each `scp` overwrites the
file of the last update.

**3. Check.** The first line waits for the start by itself and shows the version
and commit that now run; the second reads the journal since that start:

```bash
curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz | jq '{status, version, commit, integrity}'
sudo journalctl -u holzcloud --since "$(systemctl show -p ActiveEnterTimestamp --value holzcloud)" -o cat | grep -E 'pre-upgrade snapshot (written|kept)|migration applied' || echo 'no migration, no snapshot'
```

`version` and `commit` must be the new build's, and `status` and `integrity` must
read `ok`. While the first line waits, `curl` prints `Failed to connect` for each
attempt that finds nothing listening yet; those are the retries, not a failure.
Migrations run automatically on startup: the new binary applies any
pending schema changes. When there are any, the journal shows one line
`pre-upgrade snapshot written`, with the `path` of the file and the migration
`level` it holds, and then one line `migration applied` per migration. An update across two migrations showed exactly
that: the snapshot line, then `migration applied` for version 59 and for 60, and
the schema went from 58 to 60. When an update fails, systemd restarts the
service and each restart logs `pre-upgrade snapshot kept` with the `path` of the
snapshot written before the first attempt, so after a failed update the line
shows that, and the way back is *Rolling back* below. No such lines means that no migration was
pending, and in that case there is no snapshot either: the line then prints
`no migration, no snapshot` (without that, `grep` finds nothing and the line ends
with a failure status, which is not a failure of the update).

What the service does before it migrates, as observed:

- The snapshot is a file in the data directory named
  `pre-upgrade-VERSION-TIMESTAMP.sqlite`, for example
  `/opt/holzcloud/data/pre-upgrade-v0.0.25-32-g292526d-20261012-121457.sqlite`.
  VERSION is the version of the **new** binary, the one that wrote it. This is why
  the *Build* line stamps the version: a binary built without it calls itself
  `dev`, and so does the file.
- It holds the **old** schema, because it is written before the first migration
  runs, and it is verified before the migrations start. The journal line
  `pre-upgrade snapshot written` names its `path` and the migration `level` it
  holds.
- It is written only when migrations are pending. It covers the database only: media,
  templates, plugins, language files and the logo are not in it, which is one more
  reason for the backup of step 1.
- Only the newest five are kept; older ones are removed at the next update that writes one.
  Copy one out of the data directory if you want to keep it longer.
- When the migrations fail, the service ends with status 1 and systemd restarts it,
  and from 0.1.5 those restarts write no further snapshot: each of them logs
  `pre-upgrade snapshot kept` with the same `path`, and every `restore with:` line
  names that same file, the one written before the first attempt. The file
  `pre-upgrade.pending` in the data directory names that snapshot and its level until
  a migration has run through; the service removes it then. Leave it alone.
- It is readable by the service user only (mode `600`, owner `holzcloud`). It holds
  password hashes, like the database itself.
- Use the `path` of the journal line, not a name you guessed.

The unit file may change between releases: see the paragraph under *systemd
Service* and read `CHANGELOG.md`. A service that does not come up after the
replacement is restarted by systemd every five seconds, and it stops trying after
`StartLimitBurst` (five starts within 300 seconds); read the journal and see
*Recovery*. If the new version does not come up, or the data is not what you
expect, go back as described in [Rolling back](#rolling-back).

## Rolling back

**An older binary must not be started against a database that a newer binary has
migrated.** After an update that changed the schema, going back means restoring the
snapshot the service took before it migrated, binary and data together, and
**losing everything written since the update**: edits, new pages, orders, form
messages, and every change to users, sessions and API keys.

From 0.1.5 the binary keeps that rule itself. Before it does anything else with the
database it reads the migration level, and it refuses a database that a newer binary
migrated: it writes no snapshot, applies nothing and serves nothing. The journal of
`holzcloud.service` then shows the line
`refusing to start: the database schema is newer than this binary`, with the level of
the database (`db_level`) and the highest level the binary knows (`binary_level`), and
the process ends with status 1. systemd restarts it every five seconds, so the line
appears about five times, and then the unit stops trying (`StartLimitBurst`, five
starts in 300 seconds) and stays failed. Every subcommand that opens the database
(`check`, `backup`, `migrate status`, `user …`) refuses the same way, with
`error: the database is at migration level …` and status 1, so a backup taken by an
older binary against a newer database fails loudly instead of copying a schema the
binary does not know. The way out is one of the two below: the newer binary again,
or the older binary together with the snapshot. Both blocks run
`sudo systemctl reset-failed holzcloud` before the start, because a unit that hit its
start limit refuses `systemctl start`.

Binaries released before 0.1.5 do not carry this refusal. Such a binary was played
once (v0.0.10) against the database of an update that had applied the migrations 59
and 60. It started, `/healthz` and `/readyz` answered `ok` with `integrity` `ok`, the
journal said nothing about the schema, and the schema stayed at 60. It failed later,
at the first write that it did not know about: the older code stores an order without
naming the column `token`, which migration 60 added with a unique index. The first
such order is stored with an empty token, the second is refused with
`UNIQUE constraint failed: orders.token` (played as a direct insert in the statement
shape of the older code, not through the shop). Nothing shows that beforehand, so
with a binary from before 0.1.5 the limit is yours to keep. Another pair of versions
can break in another place.

Which of the two blocks below to use depends on whether **this** update wrote a
snapshot. The sign is the journal line `pre-upgrade snapshot written` at the update
(the terminal shows it instead when a subcommand of the new binary migrated first)
and a file named `pre-upgrade-VERSION-TIMESTAMP.sqlite` in the data directory, with
the version you updated to in its name and the time of that journal line. Run the
first two lines of the first block on their own and read them before you go on: the
first lists the snapshots with their time and size, the second prints the migration
level each of them holds. If they list no such file, use the second block. The
restore line takes the newest snapshot by modification time, which is wrong when this
update wrote none: an older file then belongs to an older update, and one a few
kilobytes in size is the snapshot of a first start, an empty database.

The right snapshot is the one this update wrote before its first migration. It holds
the migration level of the old binary, lower than the level of the migrated database
(the `db_level` of the refusal line, or the last `migration applied` of the update),
and the journal line `pre-upgrade snapshot written` names it with that `level`. From
0.1.5 it is the newest file even after a failed migration, because the
restarts after a failed migration write no further snapshot: each of them logs
`pre-upgrade snapshot kept` with the same `path`. So the restore line takes it, and
the journal's `restore with:` line names it too. When the very first migration of the
update fails, the database stays at the old level, and each restart writes one more
snapshot of that same level: every one of them is a way back, but together they can
push the snapshots of older updates out of the newest five. A newest file whose level
equals that of the migrated database is not the way back (a binary before 0.1.5 wrote
one at each restart after a failed migration): then copy the right file by its name
instead of using the restore line.

**1. The update wrote a snapshot.** Stop the service, put the old binary back,
remove the write-ahead files (`-wal` and `-shm`) that belong to the database being
replaced, set the migrated database aside, restore the snapshot as the service user,
reset the start counter and start:

```bash
ls -l /opt/holzcloud/data/pre-upgrade-*.sqlite
for f in /opt/holzcloud/data/pre-upgrade-*.sqlite; do echo "$f level $(sudo -u holzcloud sqlite3 "file:$f?immutable=1" 'select coalesce(max(version_id), 0) from goose_db_version where is_applied = 1')"; done
sudo systemctl stop holzcloud
sudo cp -p /opt/holzcloud/holzcloud.prev /opt/holzcloud/holzcloud
sudo rm -f /opt/holzcloud/data/holzcloud.sqlite-wal /opt/holzcloud/data/holzcloud.sqlite-shm
sudo mv /opt/holzcloud/data/holzcloud.sqlite /opt/holzcloud/data/holzcloud.sqlite.after-update
sudo -u holzcloud cp "$(ls -t /opt/holzcloud/data/pre-upgrade-*.sqlite | head -n 1)" /opt/holzcloud/data/holzcloud.sqlite
sudo systemctl reset-failed holzcloud
sudo systemctl start holzcloud
curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz | jq '{status, version, commit, integrity}'
sudo journalctl -u holzcloud --since "$(systemctl show -p ActiveEnterTimestamp --value holzcloud)" -o cat | grep -E 'pre-upgrade snapshot (written|kept)|migration applied' || echo 'no migration, no snapshot'
```

`version` must be the old build's, `status` and `integrity` must read `ok`, and the
last line must print `no migration, no snapshot`: the old binary found nothing to
migrate and wrote nothing. The service must be stopped before the files change, and
the restore must run as `holzcloud` (a plain `sudo cp` would leave the database owned
by root, and the service could not open it). `reset-failed` clears the start limit
(`StartLimitBurst` in the unit stops the restarts after five starts in five minutes);
without it a service that has hit that limit refuses to start.

**2. The update wrote no snapshot**, because no migration was pending: the two
builds have the same schema. The database is as the old version could read it, and
the old binary alone is a complete rollback. It undoes nothing and loses nothing: the
data stays as the new version left it, edits made since the update included, and only
the binary goes back:

```bash
sudo systemctl stop holzcloud
sudo cp -p /opt/holzcloud/holzcloud.prev /opt/holzcloud/holzcloud
sudo systemctl reset-failed holzcloud
sudo systemctl start holzcloud
curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8080/readyz | jq '{status, version, commit, integrity}'
```

This case was played too, with v0.0.21 and the build of this release, which have the
same schema (60 migrations each). The update wrote no snapshot and applied no
migration. After block 2, `/readyz` showed v0.0.21 with `integrity` `ok`, the schema
was still 60, a page written after the update was still served, the order and all
other row counts, the page and the media file were equal to what they had been before
the binary went back, and the restart applied nothing and wrote nothing. Equal schema
says nothing about what the newer code wrote into the rows; read the release's entry
in `CHANGELOG.md` before you rely on this for another pair of versions.

What a rollback by snapshot does, as played:

- **It can be undone.** The migrated database stays in the data directory as
  `holzcloud.sqlite.after-update`, owned by `holzcloud` with mode `600`. To undo the
  rollback, stop the service, remove the `-wal` and `-shm` files, move that file back
  over `holzcloud.sqlite`, put the new binary back and start. Delete the file once
  you no longer need it: it holds password hashes, like the database itself.
- **Ownership is kept.** The restored database is owned by the service user with
  mode `600`, and after the restart `/readyz` shows `integrity` `ok`.
- **It also undoes credential changes.** Users, sessions and API keys come back as
  the snapshot had them. A password changed since the update is the old password
  again, a session revoked since is valid again, and an API key revoked since works
  again. Sessions are rows of the database, so a restart does not clear them. Re-apply
  the changes in the admin once the service is up.
- **Files are not covered.** The snapshot holds the database only. Media,
  templates, plugins, language files and the logo added after the update stay on
  disk, and the restored database knows nothing of them. A rollback does not bring
  back files that were removed after the update; take those from the backup of
  step 1 of *Updating*.
- **Only the newest five snapshots are kept**, and a new one is written at every
  update that migrates. If more updates may happen before you roll back, copy the
  snapshot out of the data directory first.

For developers: every migration file carries a goose `Down` section, but
`holzcloud migrate` offers only `status` and `up`, no command runs them, and they
are not a rollback route. `internal/db/migrations_down_test.go` plays some of them
down and up again; nothing holds the others.

## Troubleshooting

**View logs:**

```bash
sudo journalctl -u holzcloud -f          # Follow live logs
sudo journalctl -u holzcloud --since today # Today's logs
```

**Service won't start:**

- Check logs: `sudo journalctl -u holzcloud -n 50`
- Verify binary permissions: `ls -la /opt/holzcloud/holzcloud`
- Verify data directory ownership: `ls -la /opt/holzcloud/data/`
- Test manually: `sudo -u holzcloud /opt/holzcloud/holzcloud`

**Database locked errors:**

- holzcloud-CMS uses WAL mode and a single-writer pool — this should be rare
- Check if another process has the database open: `sudo fuser /opt/holzcloud/data/holzcloud.sqlite` (`fuser` is in the package `psmisc`, see *Prerequisites*)

**Caddy not serving HTTPS:**

- Ensure your domain's DNS A record points to the server's public IP
- Check Caddy logs: `sudo journalctl -u caddy -f`
- Verify port 80 and 443 are open (router/firewall)

**High memory usage:**

- holzcloud-CMS is designed for a modest server and should use well under 100 MB at rest; 1 GB of RAM is enough for a small site
- If memory grows, check for connection leaks in logs
- A ceiling the kernel enforces is a second line behind the program's own bounds: `holzcloud.service` carries `GOMEMLIMIT` and `MemoryMax` commented out. `GOMEMLIMIT` (about two thirds of the memory the machine can spare) makes the Go runtime collect harder before it grows; `MemoryMax` (about three quarters) ends the process beyond it, and the unit restarts it. Leave both off until you know what the server needs at its busiest


## Recovery

### Locked out of the admin interface

If the administration answers 404 on the host you open and `HOLZCLOUD_ADMIN_HOST`
is set, you are on the wrong host: open the one named in the journal
(`admin_host`), or remove the variable and restart, as described in
[Admin host](#admin-host).

The login throttle is per client address; ten failures from one address block it
for 15 minutes (an IPv6 address counts by its /64). The other password checks
have their own limits, all within 15 minutes and all held in memory:

| Check | Limit |
|-------|-------|
| Sign-in | 10 failures per client address, 100 per account |
| Second step (code or recovery code) | 10 per client address, 5 per account; a sign-in ends after 3 wrong codes, also sent in parallel, and the password has to be typed again (which costs no attempt: the 5 per account are the bound) |
| Confirmation ("please confirm") and the "current password" field of a password change | 10 per client address, 5 per user |
| Password of a protected page | 10 per visitor and page, 100 per page |

The second step locks an account for 15 minutes after five wrong codes, and the
confirmation step a user after five wrong passwords: whoever knows an account's
password can use that to keep its owner out of the second step for a quarter of
an hour. That is accepted, not prevented; restarting the service is the
way back in at once.

A flood from elsewhere does not lock anybody out. An account that exists is
never forgotten while it counts, because a flood of invented addresses would
otherwise give an account under attack a fresh budget. E-mail addresses that
have no account are counted apart, at most 10,000 of them, and make room for
each other. When 10,000 client addresses are counting, a further one is held to
the account's limit (or the protected page's) alone instead of being refused.
What stays: 100 wrong tries still close one known account for up to 15 minutes.
Restarting the service clears every limit.

There is no reset link and `/admin/setup` returns 404 once a user
exists, so recovery goes through the binary:

```bash
sudo -u holzcloud HOLZCLOUD_DATA_DIR=/opt/holzcloud/data \
  /opt/holzcloud/holzcloud user list

echo -n 'a new password' | sudo -u holzcloud HOLZCLOUD_DATA_DIR=/opt/holzcloud/data \
  /opt/holzcloud/holzcloud user passwd -email admin@example.com
```

The password is read from stdin so it never reaches the shell history.
`user passwd` also signs that account out everywhere, with no restart needed. If no
admin account exists at all, create one with `holzcloud user create -email … -role admin`.

Restarting the service clears every throttle at once, since they are held in
memory. That is the break-glass for all the cases in this section.

**"Busy" answers (503 with `Retry-After`).** The sign-in, the confirmation and the
form of a protected page answer "the server is busy checking other passwords" when
every password check is in use (`HOLZCLOUD_ARGON2_CONCURRENCY` of them run at
once, two by default, each taking `HOLZCLOUD_ARGON2_MEMORY`). While the pool is
saturated nobody can sign in, the owner included. Nothing is counted against
anybody in that case, so trying again a moment later costs no attempt. A signed-in
administrator's own actions (setting a password, confirming their own) wait up to
10 seconds instead of 1.5 and get through a flood. Raise
`HOLZCLOUD_ARGON2_CONCURRENCY` only with the memory for it (the start-up line
`password checks bounded` states the peak in MB), and stop a sustained flood at the
proxy, not here.

**The journal line naming `HOLZCLOUD_TRUSTED_PROXIES`.** It means requests arrive
from a private, loopback or link-local address that `HOLZCLOUD_TRUSTED_PROXIES` does not cover,
that is, the proxy in front of the service is not trusted and every visitor
arrives as that one address. The admin's throttles (sign-in, second step,
confirmation) then count everybody together: ten wrong sign-ins from anyone close
the sign-in for everyone for 15 minutes. The gate of a protected page has no
budget per visitor in that case and meets only the page's 100 per 15 minutes, so
one stranger closes it for everyone after 100 wrong attempts. This is accepted,
not prevented. The fix is to list the proxy in
`HOLZCLOUD_TRUSTED_PROXIES`; the line appears once per start.

### Restore from a backup

Use it when the data directory is gone or wrong: a failed disk, a deleted
website, a change you want undone. On a **rebuilt server**, install first (the
*Install* and *systemd Service* sections), then copy the backup directory into
`/opt/holzcloud/backups`, for example with `sudo rsync -a` or `scp -r` from the
machine that holds it (`rsync -a` keeps the directory mode `700`). Do **not**
create an account in the setup form of the fresh box. It is open until an
account exists, anyone who reaches it first becomes the administrator, and the
restore replaces the database anyway: afterwards `/admin/setup` answers 404
again and you log in with the account the backup holds.

```bash
sudo ls -1 /opt/holzcloud/backups
sudo /opt/holzcloud/deploy/restore.sh /opt/holzcloud/backups/20260802-031500
```

The first line lists the backups; the sample name in the second is one of them.
In order, the script:

1. checks the backup **before** it touches anything, and before it stops
   anything. It refuses a directory without a `holzcloud.sqlite` or a `MANIFEST`.
   It checks the backup against `SHA256SUMS` both ways. Every listed file must
   be in the backup with that checksum, and
   every file of the backup must be listed there, the database snapshot included
   (only `SHA256SUMS` and the `MANIFEST` are not). It refuses the backup, naming
   the first file that differs from its checksum, is missing or is not listed,
   and it refuses an empty `SHA256SUMS`. A backup that has a `SHA256SUMS` is
   checked even when its `MANIFEST` does not name it. A backup made before 0.1.5
   has neither; it is restored with the notice
   `has no checksum file (made before 0.1.5); its files were not verified`. Then
   it verifies a copy of the snapshot's integrity and refuses a snapshot that
   fails, and, through `holzcloud check -files`, lists every media row whose file
   the backup lacks (the line `files: N rows checked, M missing` and one `MISSING`
   line per file);
2. asks `Stop holzcloud and replace /opt/holzcloud/data? [yes/NO]` and goes on
   only if you type `yes`; anything else prints `aborted` and exits 1;
3. stops the service;
4. moves the current data directory aside as `data.before-restore-` and a
   timestamp, never deleting it. When the data directory is a mount point (a
   data disk), it cannot be renamed; the script moves its contents into
   `.before-restore-` and a timestamp inside it instead, on the same disk. The
   disk's `lost+found` stays where it is and keeps its owner;
5. restores the database, `csrf.key` and the five directories (`media`,
   `templates`, `plugins`, `sprachen`, `marke`; a directory the backup lacks is
   skipped), sets owner and mode, starts the service and waits up to 30 seconds
   for `/readyz`.

Files that a database row names and the backup lacks are listed before the
question and again after the restore, under
`WARNING: restored, but M files that the database names are missing from the backup:`.
They do not stop the restore: a backup taken while files were being deleted is
normal and stays restorable, and you decide about the files. The script then
ends with status 3. With an installed `holzcloud` older than 0.1.5 it cannot
check media rows and says so in a `NOTICE` line. How the script ends:

- `0`: restored, every file the database names was in the backup;
- `1`: refused, aborted at the question, or failed. When it refuses or you abort,
  nothing was stopped or replaced. When the service cannot be stopped, an `ERROR`
  line says so and the data directory is not changed. When something fails after the service was stopped
  (a full disk while copying, a failed `chown`), the status is `1` whatever the
  failing command returned, the service stays stopped and
  the data directory is half written; the last line, an `ERROR` line, names
  where the previous data is and, after `to go back:`,
  the commands that put the previous data back and start the service, to run as
  root. When the service does not report ready within 30 seconds after the
  restore, the script says so and names the journal;
- `3`: restored, and the files listed above are missing.

The set-aside directory is never removed. It holds the replaced site, media
included, so two restores leave two more copies of it. Delete it by hand, once
you have looked at the restored site and accepted it.

**What comes back** is the list under *Backups*: the database, the CSRF key,
media, templates, plugins, language files and the logo. **What you rebuild by
hand**, item by item: the unit file and its drop-ins in `/etc/systemd/system`
(the install writes them), environment files, `HOLZCLOUD_SECRET_KEY` (without it
the stored mail-account passwords of the websites cannot be opened), the
`Caddyfile` and the proxy's certificate state. None of them is in the data
directory, so no backup holds them.

**How long it takes**, as an order of magnitude and not a promise: a small site
with five plugins (a backup of about 20 MB, nearly all of it the plugin modules)
was backed up in under a second and restored in about seven seconds, nearly all
of it the service starting, which loads every installed plugin (about a second
each here). 300 MiB of synthetic media added about a quarter of a second to the
copy, so roughly one second per GiB of media; the wait for `/readyz` varied by
about a second between the two readings. That was measured in a container under
amd64 emulation on an arm host, with a warm cache; a real server's disk and CPU
will differ, and a site with more plugins starts more slowly.

The restore was played from a backup the timer made into a fresh, empty container
(`deploy/test/run.sh backup-chain`). Restore stops the production unit and
polls the production `/readyz` whatever `DATA_DIR` says, so a restore pointed at
a test directory proves nothing: run it once on a spare machine before you need
it.

### A failed migration

The service takes a verified snapshot before applying migrations and logs the
exact restore command if they fail:

```
systemctl stop holzcloud && cp /opt/holzcloud/data/pre-upgrade-<version>-<ts>.sqlite \
  /opt/holzcloud/data/holzcloud.sqlite && systemctl start holzcloud
```

The snapshot it names is the one written before the first attempt, also on every
restart: from 0.1.5 a restart after a failed migration writes no further snapshot
and logs `pre-upgrade snapshot kept` with that same path instead.

That command restores the data only, and after a failed migration the binary that
runs is the NEW one, so the restarted service meets the same migration again. Go
back through [Rolling back](#rolling-back) instead, from its first block: the old
binary first (`holzcloud.prev`), then the data, with the `-wal` and `-shm` files
removed. Run `sudo systemctl reset-failed holzcloud` before the start: systemd stops
restarting the unit after five starts in five minutes (`StartLimitBurst` in the
unit), and a unit in that state refuses `systemctl start`.

### Health checks

| Endpoint | Meaning |
|----------|---------|
| `/healthz` | Liveness — a constant 200 while the process answers. Use for systemd. |
| `/readyz` | Readiness — database reachable, integrity verdict, free disk space, data directory writable. 503 when any of these fails, with a `problems` array naming the cause. |

```bash
curl -s http://127.0.0.1:8080/readyz | jq
```


## Locked out of an administrator account

Two-factor is compulsory for administrators, so a lost phone with no recovery
codes left needs shell access to the machine:

```
sudo -u holzcloud holzcloud user 2fa status
sudo -u holzcloud holzcloud user 2fa disable -email admin@example.de
```

The account can then sign in with its password alone and will be asked to enrol
a new authenticator on the next request, after typing the password once more.
Nothing else about the account changes; its password is untouched.

### Making a release

A release is never made by accident. Nothing in this repository publishes on its
own — a push to `main` changes nothing, however much it contains.

There are three ways to ask for one, and all three end in the same workflow
(`.github/workflows/release.yml`), which runs the whole test suite before it
publishes anything: a tag on broken code must not become a published release.

Every release before 1.0 is published as a pre-release. The release page says
what is new: its text is the `CHANGELOG.md` section for
that version, with GitHub's list of commits below it. So the changelog entry is
written before the release is asked for, not after. A push to the `release`
branch at a version that is already out publishes nothing and moves no tag; it
only rewrites that release's text from the changelog, which is how a corrected
entry reaches the page.

**1. The button.** *Actions → Release → Run workflow*. With no inputs it
releases the version the top of `CHANGELOG.md` names, at the head of the default
branch. That heading is written when a release is prepared, so in normal use the
release number is already decided before anybody presses anything.

**2. A push to the `release` branch.** That branch holds no work of its own; it
is a button in the shape of a branch, fast-forwarded to whatever is to be
released:

```bash
git push origin main:release
```

It exists because of where this repository is worked from. A development
environment behind an agent proxy may push branches and may not write
`refs/tags` — by git or by the API, both answered with *"Write access to this
GitHub API path is not permitted through this proxy"* — and a workflow run such
an environment DISPATCHES carries its own integration's scopes and cannot
publish either. A run started by a push carries the repository's own token and
can. So this is the one route by which such a session can produce a release, and
it takes a deliberate push to take it.

**3. A tag pushed by hand**, the way `v1.8` through `v1.10` were made. The
workflow reacts to it as it always has.

A tag that already exists is never moved: routes 1 and 2 refuse loudly rather
than overwriting a published release.

**Releasing something older.** Give the button both inputs — a tag name and the
commit it belongs to. The binary is then built from that commit rather than from
today's default branch, which is what makes a release that was missed still
honest when it is made later.
