<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Deployment

Target platform is a small `linux/amd64` server. Step-by-step instructions are in
[`deploy/DEPLOY.md`](../deploy/DEPLOY.md); this page is the summary and the
reasoning.

## Building

```bash
# Local development
go build ./cmd/holzcloud

# Production
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags="-s -w" -o holzcloud ./cmd/holzcloud
```

The binary is about 23 MB and fully self-contained: templates, assets, fonts and
migrations are embedded with `embed.FS`, and SQLite is the pure-Go
`modernc.org/sqlite`, so no C toolchain and no shared library are involved. There
are no external files to ship.

## Installing

The exact commands, with the permissions and the checks after each step, are in
[`deploy/DEPLOY.md`](../deploy/DEPLOY.md); that the document works as written is
checked by playing it command by command in a bare systemd container
([`deploy/test/run.sh`](../deploy/test/README.md)). The shape of it:

```bash
# 1. Copy the binary and the deploy directory to the server, through /tmp
scp holzcloud user@your-server:/tmp/holzcloud
scp -r deploy/ user@your-server:/tmp/deploy/

# 2. On the server: the service user first, then the directories, the binary
#    and the whole deploy directory
sudo useradd -r -s /usr/sbin/nologin holzcloud
sudo mkdir -p /opt/holzcloud/data /opt/holzcloud/backups
sudo cp /tmp/holzcloud /opt/holzcloud/holzcloud
sudo cp -r /tmp/deploy /opt/holzcloud/deploy
sudo chown -R holzcloud:holzcloud /opt/holzcloud/data /opt/holzcloud/backups
sudo chmod 700 /opt/holzcloud/data /opt/holzcloud/backups

# 3. Install the systemd service
sudo cp /tmp/deploy/holzcloud.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now holzcloud

# 4. Caddy for HTTPS (optional)
sudo cp /opt/holzcloud/deploy/Caddyfile.example /etc/caddy/Caddyfile
# edit the domains, then: sudo systemctl reload caddy

# 5. Backups: the script lives in the deploy directory, the timer runs it
sudo cp /opt/holzcloud/deploy/holzcloud-backup.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now holzcloud-backup.timer
```

Updating and going back are in the same document (*Updating* and *Rolling back*):
an update keeps the old binary as `/opt/holzcloud/holzcloud.prev` and takes a
backup first, and a rollback after a migration restores the snapshot the service
wrote before it migrated.

| File in `deploy/` | Purpose |
|---|---|
| `holzcloud.service` | systemd unit with hardening (`ProtectSystem`, `NoNewPrivileges`, …) |
| `Caddyfile.example` | Caddy reverse proxy with automatic HTTPS |
| `backup.sh`, `restore.sh` | WAL-safe SQLite backup plus an rsync of the data directories (media, templates, plugins, language files, logo), and the way back; installed to `/opt/holzcloud/deploy` |
| `holzcloud-backup.{service,timer}` | the unit and the daily timer that run `backup.sh` |
| `DEPLOY.md` | step-by-step setup for a Debian/Ubuntu amd64 server |
| `journald-holzcloud.conf` | journald drop-in that keeps the journal for 14 days; installed to `/etc/systemd/journald.conf.d/` |

**Log retention.** The request log holds each visitor's address cut to /24
(IPv4) or /48 (IPv6), never the whole address. `journald-holzcloud.conf` limits
how long the journal keeps it. Install and check it:

```
sudo install -D -m 0644 deploy/journald-holzcloud.conf /etc/systemd/journald.conf.d/holzcloud.conf
sudo systemctl restart systemd-journald
systemd-analyze cat-config systemd/journald.conf
```

The last command must list `MaxRetentionSec=14d` and `MaxFileSec=1d`. Two limits:
the setting is system-wide, because journald has no per-unit retention, so it
applies to the logs of every unit on the host; and it was not yet confirmed on a
real host, so the check command is the confirmation.

The unit also limits socket families, system calls and capabilities and sets
`UMask=0077`. `ReadWritePaths` lists `/opt/holzcloud/data`; a data directory
elsewhere means editing that line. An existing installation copies the new unit,
runs `sudo systemctl daemon-reload && sudo systemctl restart holzcloud`, then
checks `journalctl -u holzcloud` and `systemd-analyze security holzcloud`. The
program sets this umask itself, in a container and as a subcommand too; only
`holzcloud export` writes files others can read.

Behind TLS, set `HOLZCLOUD_SECURE=true` so cookies are marked Secure. See
[configuration](configuration.md).

## The command line

The same binary is the maintenance tool, and every subcommand honours the same
`HOLZCLOUD_*` environment variables as the server:

```
holzcloud [serve]                 run the HTTP server (default)
holzcloud version                 print version and commit
holzcloud user list|create|passwd manage accounts
holzcloud user 2fa status|disable the way back in when a phone is lost
holzcloud user sso                link an account to single sign-on, or forget what it remembers
holzcloud backup <dir>            write a verified database snapshot
holzcloud migrate status|up       show or apply pending migrations
holzcloud compact                 rebuild the search index and the database file (VACUUM)
holzcloud rerender                re-render every page from its Markdown
holzcloud thumbnails [-force]     generate the scaled copies of older images; -force rebuilds them for every image
holzcloud check                   run an integrity check
holzcloud template check <path>   check a template directory or .zip
holzcloud template spec           print the template authoring specification
holzcloud ai key create           create a key for an AI assistant (-name, -level read|content|admin, -customer-data)
holzcloud ai key list|revoke <id> show or withdraw the keys
holzcloud export -website <id|domain> <dir>
                                  write a website as plain HTML files
```

`holzcloud export` asks the server's own router for every address the website
links to — pages, lists, feed, sitemap, theme files, media — and writes the
answers into an empty directory, ready for any static host. A list's second
page, `/blog?seite=2`, becomes `/blog/seite/2/`, a redirect becomes a page that
forwards without a script, and the site's 404 page is `404.html`. What only a
running server can do is left out and named in the report: search, forms,
protected pages, the shop's cart and checkout.

Passwords are read from stdin, so they never reach the shell history:

```bash
echo -n 'new password' | holzcloud user passwd -email admin@example.com
```

`holzcloud user passwd` also signs that account out everywhere, with no restart
needed.

## Backups

`/opt/holzcloud/deploy/backup.sh` writes a WAL-safe snapshot of the database and
copies `csrf.key` and the directories `media`, `templates`, `plugins`, `sprachen`
and `marke` (uploads, uploaded templates, installed plugin modules, language files
and the logo). It does not hold the pre-upgrade snapshots, and nothing outside the
data directory: the unit file, environment files, `HOLZCLOUD_SECRET_KEY` and the
proxy configuration. The database and the files are taken one after the other, not
at one instant. `deploy/DEPLOY.md` has the details and the restore procedure.

Beyond the backup, each website can be downloaded as a readable archive — see
[import and export](import-export.md). The two are not the same thing: the
database file is a backup of the installation, a bundle is one website in a form
that survives the installation.

## Docker

A `Dockerfile` is in the repository. The image is a static binary on a minimal
base; mount the data directory as a volume and set the environment as above.

## Signing in through an identity provider

Optional, off unless asked for, and reversible by deleting an environment block.
`deploy/DEPLOY.md` has the whole procedure and the shipped `Caddyfile.example`;
this is the shape of it and the two things worth knowing before you start.

Authentik sits in front as a **forward-auth** outpost: the reverse proxy asks it
about every admin request, and on a yes it copies the person's identity into
request headers. holzcloud-CMS believes those headers only from a peer it already
trusts and only alongside a shared secret it compares in constant time — and it
deletes any such header a *visitor* sent, before anything downstream can read
one. That deletion happens in two places on purpose, here and in the proxy, and
the reason is that neither one is enough alone.

Two things are the operator's to check once against their own installation, and
`DEPLOY.md` says so rather than claiming them:

- **Caddy must be 2.11.2 or newer.** 2.10.0 through 2.11.1 do not remove the
  client's own identity headers on the forward-auth path (CVE-2026-30851), and
  the stable apt package may well be one of them.
- **The shipped example deletes the underscore spellings itself** —
  `X_authentik_username` and its three siblings — because Caddy's own fix
  removes only the canonical hyphenated names. Measured against 2.11.4, not
  inferred from the advisory.

And one consequence that is easy to miss: with single sign-on on, this
installation's **second factor is the one the identity provider enforces**. That
is a deliberate decision, the admin says so on two screens, and it means an
Authentik without a second factor is a holzcloud-CMS without one.

## Versioning

holzcloud-CMS is in **beta** from 0.1.0. The first tag and release in this
repository is **`v0.1.6`**.
Until 1.0 a release may break what the one before it did: back up before every
update and read the changelog first.
Every 0.x release is published as a pre-release. What 0.1.x promises and what it
does not is written in [beta.md](beta.md). The admin screen names the stage of
the running version: alpha below 0.1, beta from 0.1, nothing from 1.0.

The code is older than this repository. It was developed elsewhere first and the
repository was set up anew with 0.1.6, as a single commit. Releases and tags
before `v0.1.6` are not available here; their entries remain in `CHANGELOG.md`.

That a tag has to be there at all has a practical reason. The version is written
into the binary at build time:

```
-ldflags "-X main.Version=$(git describe --tags --always) ..."
```

`git describe` only finds tags reachable from `HEAD`. With none there, `--always`
takes over and a bare commit hash ends up in the binary instead of a version. With
a release tag there is one.

What a running binary thinks of itself, ask it directly:

```bash
./holzcloud version        # also -version and --version
```
