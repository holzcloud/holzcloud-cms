<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# What the beta promises, and what it does not

The promises below were shown with builds of 0.1.5. They were not played again
for 0.1.6, 0.1.7, 0.1.8, 0.1.9, 0.1.10, 0.1.11, 0.1.12, 0.1.13, 0.1.14 or 0.1.15, so read them as evidence about 0.1.5 and as the intent for
the releases after it. 0.1.5 and older releases come from before this repository
and cannot be downloaded here.

## What beta means here

Beta here means that you can run 0.1.5 for real as long as you keep backups, and that it is not feature-frozen: features, settings and the template contract may still change or go away from one release to the next. The schema and the migrations are not promised stable either: an update may add migrations, and an older binary must not be started against a migrated database, which is the limit that leads the *Rolling back* section of `deploy/DEPLOY.md`. From 0.1.5 the binary keeps that rule itself: it refuses a database that a newer binary migrated and names both levels, and the way back after an update is the pre-upgrade snapshot together with the previous binary; a binary released before 0.1.5 does not refuse. The lists below are the whole promise; anything that is not in them is not promised. A restore you have tried somewhere other than production is worth more than any sentence here, so try one before you need it.

## What 0.1.5 promises

Every promise below was shown in a Debian 12 container with systemd as PID 1, amd64 under emulation on an arm64 host, unless it says otherwise; none is about a real server. The container runs are made with `deploy/test/run.sh` (see `deploy/test/README.md`), and the hermetic script tests with `deploy/test/backup-robust.sh` and `deploy/test/restore-robust.sh`.

### The unit

- The hardened unit starts under real systemd 252 and the site answers. On the emulated platform the first start crashed, and the unit needed a container-only drop-in there.
- `MemoryDenyWriteExecute=true` stays in the unit: all five plugins load and run under it on wazero's interpreter fallback, with the directive enforced. This was shown on native arm64 and once on a native amd64 GitHub-hosted runner; under amd64 emulation seccomp is not enforced and such a run proves nothing.
- The exposure level that `systemd-analyze security` reports for the unit was measured (1.3 online and 1.4 offline on systemd 252, 1.3 and 1.3 on systemd 257), and the unit was not tuned to improve it.

### Install, update and rollback

- A fresh install by the text of `deploy/DEPLOY.md`, played command by command, works, with the Caddyfile validated and no secret leaked.
- An update across migrations and a rollback were played, in both situations a real update produces (with a snapshot, and binary only).
- Six updates in a row on one data directory each wrote one pre-upgrade snapshot, named with the version of the new build and holding the level from before the update, and after every update the data directory held exactly the newest five snapshots; each removal is named in the journal of that update. The six builds were throwaway builds of this tree with one no-op migration more each, not releases.
- An update to a build whose second migration failed stopped the service with the failing migration named in the journal and the one before it logged as applied. Every restart kept the one pre-upgrade snapshot written before the first attempt, wrote no snapshot of the half-migrated database and named that snapshot in its `restore with:` line. *Rolling back* block 1, played as written, put the previous binary and that snapshot back and started the previous binary on a database whose schema, tables, rows and files equal those before the update, and kept the migrated database aside as `holzcloud.sqlite.after-update`.
- A binary of 0.1.5 refuses a database that a newer binary migrated, with a sentence that names both levels and the way back, and never answers. Binaries released before 0.1.5 do not carry this refusal.

### Backups and restore

- A backup of the database and the media, made by hand and again by the timer, is whole, and it carries media, templates, plugins, language file, logo and the CSRF key.
- A backup that the timer's service made restores with `restore.sh` into a different, empty system with working pages, media, login and plugins, and the restore passes its own checks. Four refusals (a damaged database, no database, the answer no, too little disk) leave the live data untouched.
- The shipped `holzcloud-backup.timer` starts the shipped, hardened `holzcloud-backup.service` at its own 03:15 entry, with no drop-in and no person, and the backup it leaves is whole. To make 03:15 arrive within two minutes the time zone of the container was moved.
- After a stop of the container that spans 03:15, the shipped timer starts the shipped service within about three minutes, because of `Persistent=true`; the same calendar without `Persistent` stays silent.
- The shipped timer delays its start by a random time from 0 to 300 seconds, and the run lands inside the window.
- With `REMOTE_TARGET` set, the whole backup root arrives on another host, byte for byte, and a site restored from that copy alone has its pages, its media and its login. The other host was a second container on the same network.
- Retention deletes old backup directories by whole days from 31 days of age and never earlier, and the sandbox of the unit allows the removal.
- A first media copy that ends with `rsync` status 24 is repeated once; a status 24 that recurs ends the night with status 24 and a message that names the copy. A night that fails, for lack of space or for a recurring status 24, ends with the status of the failure, removes the directory it made and leaves earlier backups unchanged; the next night is not refused by the free-space guard.
- A backup that the release 0.1.0 made with its own `backup.sh` restores with the `restore.sh` of this release, and a backup made by 0.1.1 at migration level 60 restores into 0.1.5 at level 69: `restore.sh` tries the migrations on a copy before it stops anything, and the first start writes one pre-upgrade snapshot and applies the migrations.
- Every backup directory carries a `SHA256SUMS` over the database snapshot and every other file of the night, and `restore.sh` refuses a backup in which a listed file differs from its checksum or is missing, naming the first such file, before it stops anything; that includes a byte flipped inside a database page that still passes the integrity check. A backup made before 0.1.5 has no checksum file; it restores with a notice that its files were not verified.
- When database rows name files that the backup lacks, `restore.sh` restores the site, lists the files before its question and again after the restore, and ends with status 3.
- A retention step that cannot remove an old backup directory names that directory in the journal, the night keeps its backup, and the unit ends with status 40.
- The documents say what no backup holds, so that you rebuild it by hand: the unit file and its drop-ins, environment files, `HOLZCLOUD_SECRET_KEY` with the payment and mail credentials, the proxy configuration and the certificate state, and the pre-upgrade snapshots in the data directory.
- On an emulated amd64 container a backup took about a second and a restore about eight seconds, at 20 MB and at 320 MB of backup; on a native amd64 runner a backup took about half a second and a restore about three and a half seconds. These are not a promise of speed.

### In a browser

These ran once in headless Chromium against a development server on loopback over plain http, not in a container and not behind Caddy.

- An administrator created in the admin, behind the question for the password of the administrator who creates her, is forced at her first sign-in through the two-step enrolment, is shown ten recovery codes, is asked for a code at the next sign-in, and can use a recovery code once and not twice.
- Two visitors order through the product page, the basket and the checkout, one with invoice and one with prepayment; each lands on a confirmation page with an order number, and both orders are in the admin with their payment method. The shop sets no cookie before the visitor acts.
- A message sent through the contact form arrives in the admin, and a submission that fills the hidden field gets the same answer as a real one, is not among the messages and is listed in quarantine with its reason.

## What 0.1.5 does not promise

These are the limits, each one named. If a use of 0.1.5 needs one of them, it needs a run of its own first.

### The nightly backup and a restore

- The clock and the zone of a real server were not in play, and daylight saving was not tested.
- A real power cycle and the boot ordering of the timer, the clock and the network were not tested: the container was stopped and started.
- Whether the random delay is drawn uniformly was not tested.
- A real network between two real machines was not in play for the off-site copy, and no host key was compared by fingerprint. The pull of the copy back onto a rebuilt server by `rsync -a` was not played.
- Retention on elapsed real time was not tested: the ages of the directories were planted file times.
- The backup is not atomic: one taken while pages are saved and media is uploaded can restore a site whose database and media disagree, because the window between the two copies is real. Under load the disagreement was reproduced in both directions. The window grows with the media tree, and no tree of production size was used.
- A restore on a real server was not made: every restore went into a throwaway container, with no separate data volume, a warm cache and no real network copy.
- A real disk that is nearly full was not played: root-reserved blocks, a backup root on the data directory's own filesystem and a different `MIN_FREE_MB` were not in play.
- The consequence of losing `HOLZCLOUD_SECRET_KEY` is stated in `deploy/DEPLOY.md` and was never played.
- A restore through a browser was not seen: the login and the pages were checked by `curl`, by status codes, hashes and counts.
- A file that vanishes during the media copy a second time ends the night without a backup. Under the shipped unit the status 24 was delivered by a stand-in for `rsync`, not by a file that really vanished.
- A directory without a `MANIFEST` can still be left: SIGKILL, the kernel's out-of-memory kill and a power loss cannot be trapped, and a directory that an earlier night of an older script left stays until it is removed by hand. The termination signal was played by the hermetic test only.
- The timer firing at 03:15 with the scripts of 0.1.5 was not played, and neither were `ERROR: retention could not list`, the off-site copy, which now runs before retention, and a retention step that leaves a `lost+found` alone; the hermetic tests play them.
- A key and `known_hosts` in the service user's home do not work in the shipped unit (`ProtectHome=true`); `deploy/DEPLOY.md` names the layout that works, under `/opt/holzcloud/offsite-ssh`.
- The off-site copy is a mirror: what the box prunes or loses, the copy loses at the next run, and a failed copy shows as a failed unit and not as a missing backup.
- A checksum is no signature: whoever can write a backup can rewrite a file and its line in `SHA256SUMS` alike. A file added to a backup after the night, a symbolic link or a special file is refused, but that was played by the hermetic tests only.
- Real bit rot on a disk was not played: the flipped byte was chosen by hand.
- A file name with a backslash or a newline, an installed `holzcloud` older than 0.1.5 under the `restore.sh` of 0.1.5, a restore that fails after the service was stopped, a stop that fails, and a data directory that is a mount point were played by the hermetic tests only.
- Native amd64 timing of the checksum step was not measured.
- A restore across a migration was played for one pair of releases and one backup made by hand, from v0.1.1 into 0.1.5; 0.1.2 to 0.1.4 were not played as sources, and neither was a backup that the timer made. It was not played on a real server, with a database of production size, or with orders, form messages and a second factor in the backup.

### Install, update and rollback

- A real VPS image and its package set, such as Ubuntu 24.04, were not played: the install ran on Debian 12 only.
- Certificate issuance and everything behind it were not played: DNS, ACME, the proxy reaching the service, and a browser over https.
- A rollback of media and templates is not promised: the snapshot holds the database only.
- The single sign-on paths (Authentik forward authentication and OpenID Connect) were not played.
- A reboot with the units enabled was not made.
- A database of production size was not used.
- The update chain was played with throwaway builds and not with releases. Updates spread over weeks, an update without a pending migration between migrating ones, an update whose migrations a subcommand applied before the service started, and a restore from one of the kept snapshots were not played in the chain.
- A migration that fails for another reason than a missing table, such as a full disk or a process killed in the middle of a migration, was not played, and neither was an update whose first migration fails.
- A failing build released before 0.1.5 was not played: such a binary does not keep the snapshot from before the update over its restarts.
- An operator who resets the failed unit and starts the failing build again was not played, and neither were *Rolling back* block 2, for an update that wrote no snapshot, nor undoing the rollback with `holzcloud.sqlite.after-update`.

### The unit and the platform

- No native amd64 run was made on a real server: the one native amd64 run was made on a GitHub-hosted runner, a virtual machine on shared hardware, in a privileged container with Debian's systemd 252, not under the host's own systemd.
- Of the seccomp-based directives, only `MemoryDenyWriteExecute` and the address-family directive were probed for effect. `SystemCallFilter` and the rest were not, and under the amd64 emulation none of them is enforced.
- Systemd versions other than 252 and 257 were not measured, such as systemd 255 on Ubuntu 24.04.
- Debian 12 on real hardware was not measured.
- The privileged shared-kernel container hides what the resource directives do on a server: they were not tested for effect.
- A data directory without a separate mount was the only case: `RequiresMountsFor` was not exercised.
- The sixth restore within five minutes on one host meets the start limit of the unit (`StartLimitIntervalSec=300`, `StartLimitBurst=5`) and fails to start the service until `systemctl reset-failed holzcloud` has been run.

### The product itself

- Features, settings and the template contract may change or be removed between releases without a transition period.
- The schema and the migrations are still not promised stable: an update may add migrations, and an older binary does not run against a database that a newer binary migrated. Going back after an update is the pre-upgrade snapshot together with the previous binary, and media and templates come back from a backup and not from the snapshot.
- The browser flows ran against a development server and not behind Caddy over https: plain http on loopback, without systemd, without the settings of the unit and without `HOLZCLOUD_SECURE`.
- Payrexx, a real mail delivery, JavaScript off and browsers other than headless Chromium were not played.
- A form sent too fast, an authenticator app with its QR code, administrators who sign in through single sign-on, and the later states of an order and the stock after it were not played.

## Where the stage is shown

The admin screen names the stage of the build it runs: a tag in the sidebar, a line on the login page and a notice on the dashboard. The label is derived from the version number, not written by hand: `web.StageOf` in `internal/web/layoutdata.go` gives *alpha* for 0.0.x and for anything that is not a version number, *beta* for every 0.y.z with y of 1 or more, and nothing from 1.0 on. A `-alpha` or `-beta` suffix on the tag wins over the number.
