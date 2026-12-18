<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
<p align="center">
  <img src="docs/brand/banner.png" alt="holzcloud-CMS: a self-hosted CMS with no JavaScript and nothing from third parties, run by Claude or ChatGPT over MCP">
</p>

<p align="center">
  <img src="https://img.shields.io/badge/status-beta-e3a36b?style=flat-square&labelColor=14201c" alt="Status: beta">
  <a href="https://github.com/holzcloud/holzcloud-cms/releases"><img src="https://img.shields.io/github/v/release/holzcloud/holzcloud-cms?include_prereleases&style=flat-square&color=8fd0ba&labelColor=14201c" alt="Latest release"></a>
  <a href="https://github.com/holzcloud/holzcloud-cms/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/holzcloud/holzcloud-cms/ci.yml?branch=main&style=flat-square&labelColor=14201c&label=CI" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/holzcloud/holzcloud-cms?style=flat-square&color=8fd0ba&labelColor=14201c" alt="AGPL-3.0"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/holzcloud/holzcloud-cms"><img src="https://api.scorecard.dev/projects/github.com/holzcloud/holzcloud-cms/badge" alt="OpenSSF Scorecard"></a>
</p>

**holzcloud-CMS** is a self-hosted CMS written in Go that runs many websites
from one binary and one SQLite file, and **it is built to be run by an AI
assistant**: Claude, ChatGPT or any MCP client can write, translate and publish
through a built-in MCP server with about 140 tools. Its sites ship no JavaScript
and load nothing from third parties, so they are fast and need no cookie banner.
Made in Switzerland, free software under the AGPL-3.0.

[Project page](https://holzcloud.ch/holzcloud-cms) ·
[Releases](https://github.com/holzcloud/holzcloud-cms/releases) ·
[Documentation](#documentation)

> [!WARNING]
> **Beta: safe to run with backups, not feature-frozen.** Features, settings, the
> template contract and the AI tools can still change from one release to the
> next, and the database schema is not promised stable. Back up the data
> directory before every update and read the [changelog](CHANGELOG.md). What
> 0.1.x promises and what it does not is written in
> [docs/beta.md](docs/beta.md); the admin screen names the stage of the
> running version (alpha below 0.1, beta from 0.1, nothing from 1.0).

![The page editor: Markdown with elements between the text, the live preview beside it](docs/screenshots/editor.png)

## Why

- **Run it with your own AI assistant.** The headline feature: a built-in
  [MCP server](docs/ai-access.md) with about 140 tools lets Claude, ChatGPT or
  any MCP client do everything the admin can: write and translate pages, upload
  images, arrange menus, run the shop. Connecting takes an address and one
  consent (OAuth). New pages stay drafts until you publish them, every change is
  kept as a version, and the server never calls an AI itself.
- **No JavaScript on the websites.** The eight built-in templates ship none, and
  an uploaded template with a script, an `onclick` or a `javascript:` link is
  refused. Visitors get HTML and CSS.
- **Nothing loaded from third parties.** No CDN, web fonts, analytics, embeds or
  update check; fonts are compiled into the binary and every page carries a
  `default-src 'self'` content security policy. That is why a site needs no
  cookie banner, which suits GDPR.
- **The admin works without JavaScript too.** Every action is an ordinary form;
  [htmx](https://htmx.org), served from this server, only makes it quicker.
- **One static binary, one SQLite file.** No database server, no PHP, no Node,
  no build step. Built for a small Linux server. Every backup carries a checksum
  file, and the restore refuses a damaged one and names the media files it lacks.
- **Many websites, many domains.** Requests are routed by `Host`. Sites can be
  multilingual, with `hreflang` and a language picker; the admin comes in German,
  English, French, Italian and Spanish. The built-in search finds what a visitor
  can read on the page, in the visitor's own language.
- **A shop for Switzerland.** Products with stock, orders by invoice or payment
  in advance (Payrexx optional), prices in CHF, with or without VAT.
- **Privacy handled per website.** Choose the legal frameworks that apply (EU,
  Switzerland, United Kingdom, United States) and get drafts of the privacy
  statement and the imprint in five languages. Find a person's data to hand it
  over, correct it or erase it; retention periods delete expired personal data
  once a day on their own.
- **No lock-in.** A whole website exports as one readable archive, there is a
  WordPress importer, and `holzcloud export` writes a static copy any web host
  can serve.

It covers what many people use WordPress for (pages, posts, media, menus,
multilingual sites, SEO, a small shop), with content kinds and fields of your
own in the manner of Statamic.

## A look around

![The page list with a number on every rail item that has something waiting](docs/screenshots/admin-pages.png)

![Design settings: colours, typeface and text width beside a live phone and desktop preview](docs/screenshots/design.png)

![The shop overview, opening on what is to be done: overdue payments, orders to send, products running out](docs/screenshots/shop-overview.png)

![Values: a phone number or a price is kept once per website and written into a sentence as a placeholder](docs/screenshots/values.png)

![Privacy: the data held about one person, with the choice to download, print an answer or erase it](docs/screenshots/privacy.png)

![A website served by holzcloud-CMS with the Weide template](docs/screenshots/public-site.jpg)

![What is new: one tab per main version, the versions below it as cards, new things first and fixes after](docs/screenshots/whats-new.png)

More screens, such as the media library and custom fields, are described in
[Publishing](docs/publishing.md#the-admin-at-a-glance). The screenshots show a
fictional site; a complete one to import is in [`sites/`](sites/README.md).

## Install

Download `holzcloud-linux-amd64` from the
[newest release](https://github.com/holzcloud/holzcloud-cms/releases), check it
against the `.sha256` file beside it (and, if you like, its signed provenance:
[Verifying a release](SECURITY.md#verifying-a-release)), then:

```sh
chmod +x holzcloud-linux-amd64
./holzcloud-linux-amd64
```

Open <http://localhost:8080/admin>, create the first account (administrators set
up a TOTP second factor right after), then add a website and its domain under
**Websites**.

There is also a container image, `ghcr.io/holzcloud/holzcloud-cms`. To build
from source you need Go 1.26 and nothing else:

```sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o holzcloud ./cmd/holzcloud
```

Configuration is a set of `HOLZCLOUD_*` variables. A hardened systemd unit, a
Caddyfile for automatic HTTPS and a WAL-safe backup script are in
[`deploy/`](deploy/DEPLOY.md). Since 0.1.13 `HOLZCLOUD_ADMIN_HOST` keeps the
administration, the sign-in and the AI address on one host name of their own
([Admin host](deploy/DEPLOY.md#admin-host)).

## Documentation

- [Deploying](deploy/DEPLOY.md): systemd, Caddy, backups, single sign-on
- [Beta criteria](docs/beta.md): what 0.1.x promises and what it does not
- [What 1.0 will promise](docs/stable.md): the template contract, data, migrations, updates and platforms, and what is still missing
- [Configuration](docs/configuration.md): every environment variable, e-mail
- [Content model](docs/content-model.md): fields, content kinds, block kinds
- [Publishing](docs/publishing.md): pages, menus, media, templates, design, SEO, plugins
- [Multilingual](docs/multilingual.md)
- [Security](docs/security.md): threat model, two-factor, sign-in through OpenID Connect
- [Import and export](docs/import-export.md)
- [AI access](docs/ai-access.md): the MCP endpoint, key levels, tools
- [Architecture](docs/architecture.md) and [deployment and versioning](docs/deployment.md)
- [Changelog](CHANGELOG.md), [contributing](CONTRIBUTING.md), [security policy](SECURITY.md)
- Questions and ideas: the [forum](https://github.com/holzcloud/holzcloud-cms/discussions)

## Licence

[GNU Affero General Public License v3](LICENSE) (`AGPL-3.0-only`), © holzcloud.ch;
every file says so itself or through [`REUSE.toml`](REUSE.toml).
[NOTICE](NOTICE) names the way to reach a human and what is reproduced from
where. Running it for yourself or for
clients obliges you to nothing beyond keeping the notices; if you offer a
modified version to others over a network, they are entitled to your changes.
The licence texts of everything the binary contains from others (the Go modules,
the Go runtime, htmx and the fonts) are embedded: `holzcloud licenses` prints
them, the admin About page links to them, and every release carries them as
`THIRD-PARTY-NOTICES.txt`. The fonts (Manrope, JetBrains Mono) are under the SIL
Open Font License 1.1, and its text lies beside every copy of them in the
themes; [`VENDOR.md`](cmd/holzcloud/assets/VENDOR.md) is the provenance record.
Contributions are accepted under the same licence.

The name and the mark are not under the AGPL. The files listed in
[TRADEMARKS.md](TRADEMARKS.md) are under a licence of their own,
[LicenseRef-holzcloud-Brand](LICENSES/LicenseRef-holzcloud-Brand.txt):
unchanged copies of the program may be passed on with them, and a fork replaces
them. [NOTICE](NOTICE) also states the additional terms under section 7 of the
AGPL.

The names of other products and projects that appear here (Claude, ChatGPT,
htmx, Manrope, JetBrains Mono, WordPress, Statamic, Payrexx) belong to their
owners. This project is not connected with any of them; they are named because a
description without them would not say what the program works with. The chat
window in the banner is drawn, not a screenshot, and names a client to say which
protocol is spoken.
