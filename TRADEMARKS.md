<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# The name and the mark

holzcloud-CMS is free software. Its name and its mark are the part that is not
free to take: they say who publishes a program. This page says in plain words
what you may do with them. The binding texts are
[LicenseRef-holzcloud-Brand](LICENSES/LicenseRef-holzcloud-Brand.txt) and the
additional terms in [NOTICE](NOTICE).

## What is covered

- the names holzcloud-CMS and holzcloud.ch
- the mark: the cloud on the wooden board
- the holzcloud family mark in the built-in template `holzcloud`, with the wood
  texture that belongs to it

## What this rests on

Neither the name nor the mark is registered as a trademark.

The mark is a drawing. holzcloud.ch holds the copyright in it and publishes it
under LicenseRef-holzcloud-Brand, not under the AGPL.

For the names there are the additional terms under section 7 of the AGPL, which
NOTICE states, and the general rule that nobody may pass off their product as
somebody else's.

## What you may do without asking

- Pass on unchanged copies of holzcloud-CMS with the name and the mark in them:
  the source code, a clone or mirror of the repository, the program, the
  container image, the release files, an unchanged build from the published
  source, a distribution package that changes no file of the program.
- Run it and show the mark while it runs, in the admin and on your websites.
  Setting your own name, logo or colours in the program is configuration.
- Run your own installation, changed or not, for your own websites and those of
  the people you look after, as long as you do not pass it on. Where the AGPL
  obliges you to offer its users the source code, the mark may stay in it.
- Write about holzcloud-CMS, show it and link to it, without altering the mark
  and without suggesting that holzcloud.ch endorses you.
- Keep a fork, also a public one, to prepare changes you send back here.

Do not alter the mark itself: no other colours, shapes or arrangement. Scaling
it evenly is fine.

## What a fork has to do

If you pass on a changed version, or offer one to others under your own name,
also as a service:

1. Replace or remove the files below.
2. Change `ProductName` in
   [`internal/branding/branding.go`](internal/branding/branding.go). That is the
   one place where the program takes its name from.
3. Use your own name in the README and the documentation.

You may say truthfully that your program is "based on holzcloud-CMS".

Files that are only name and mark (`LicenseRef-holzcloud-Brand`):

| File | What it is |
|---|---|
| `docs/brand/holzcloud-mark.svg` | the mark |
| `docs/brand/holzcloud-mark-indigo.svg` | the mark in indigo |
| `docs/brand/holzcloud-tile.svg` | the mark as a tile |
| `docs/brand/banner.png` | the README banner |
| `docs/brand/holzcloud-social.png` | the social preview card |
| `docs/brand/src/banner.html` | source of the banner |
| `docs/brand/src/social.html` | source of the social card |
| `docs/brand/src/common.css` | their shared styles |
| `cmd/holzcloud/assets/favicon.svg` | the admin's tab icon |
| `cmd/holzcloud/templates/admin/brand_mark.html` | the mark inside the admin |
| `cmd/holzcloud/templates/public/holzcloud/favicon.svg` | the template's tab icon |

Files that are AGPL with the mark inside them
(`AGPL-3.0-only AND LicenseRef-holzcloud-Brand`). Replace the drawing and keep
the code, or replace the whole file:

| File | Where the mark is |
|---|---|
| `cmd/holzcloud/templates/public/holzcloud/layout.html` | the family mark, drawn inline |
| `cmd/holzcloud/templates/public/holzcloud/home.html` | the family mark, drawn inline |
| `cmd/holzcloud/templates/public/holzcloud/style.css` | the wood texture of the family mark |
| `docs/screenshots/admin-pages.png` | screenshot with the mark |
| `docs/screenshots/custom-fields.png` | screenshot with the mark |
| `docs/screenshots/design.png` | screenshot with the mark |
| `docs/screenshots/editor.png` | screenshot with the mark |
| `docs/screenshots/media-library.png` | screenshot with the mark |
| `docs/screenshots/privacy.png` | screenshot with the mark |
| `docs/screenshots/shop-overview.png` | screenshot with the mark |
| `docs/screenshots/values.png` | screenshot with the mark |
| `docs/screenshots/whats-new.png` | screenshot with the mark |

`layout.html` names `style.css` with a version taken from its content; a test
tells you the new value after you change the stylesheet.

## What may stay

Technical identifiers: the Go module path `github.com/holzcloud/holzcloud-cms`,
the command `holzcloud`, the environment variables `HOLZCLOUD_*`, the names of
the systemd units and directories, and the template identifier `holzcloud`.
Renaming them would break imports and installations, and they do not tell anyone
who publishes the program. A fork may change them and does not have to.

## Older versions

Every version published before this change, up to and including 0.1.7, was
published with all of its files under the AGPL, the mark included. That stays so
for those copies. The rules above apply to later versions.

## Names of others

The names of other products and projects that appear in this repository belong
to their owners. This project is not connected with any of them.

## Contact

<https://github.com/holzcloud/holzcloud-cms>: an issue, the forum under
Discussions, or, for anything that has to stay private, the advisory channel
named in [SECURITY.md](SECURITY.md).
