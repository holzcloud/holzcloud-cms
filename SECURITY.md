<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Reporting a vulnerability

Please do **not** report a vulnerability through a public issue.

Use GitHub's private channel instead:
[**Report a vulnerability**](https://github.com/holzcloud/holzcloud-cms/security/advisories/new).
Only the maintainer sees the report, and you can keep writing in it until the
matter is fixed.

If that is not possible for you, open an issue titled "Security — requesting
contact" and **without details**; we will then agree on another way.

## What happens next

This is a project maintained by a single person in their spare time. I aim for a
first reply within a week and for a fix as soon as I have understood what needs
doing. I cannot promise deadlines and I pay no bounties.

If you would like to set a deadline for disclosure: 90 days is customary and fine
by me. Just say so in the report.

You will be named in the fix if you would like to be — tell me under which name.

## What counts as a vulnerability

Anything that lets somebody do more than they are entitled to is of interest:

- Access to other websites in an installation that hosts several
- Content reachable without signing in that should not be — drafts, protected
  pages, enquiries, orders, uploaded files
- Executing code through an uploaded template or an uploaded file
- Bypassing the login, the second factor or the separation of roles
- Scripts that come to execution in the admin
- Manipulating prices or stock — an order that stores a price other than the one
  on the page at the time

Not of interest, even when a scanner flags it:

- Missing security headers on `/healthz` or `/readyz`
- User enumeration through the login form — there is none; every failed attempt
  answers the same. If you find otherwise, that is a vulnerability.
- Disclosure of the version in use. It is in the startup log on purpose.
- Reports consisting only of a tool's output, without anybody having checked
  whether something can actually be achieved with it

## What the project does by itself

So you can judge what has already been dealt with:

- Template archives are refused at upload if they contain JavaScript or
  references to foreign servers, and are rendered before being accepted
- The `Content-Security-Policy` forbids foreign sources on every response; in the
  admin it additionally forbids every script in the document
- Passwords with Argon2id; the second factor is compulsory for administrator
  accounts
- CSRF on all changing requests, including those over htmx
- Zip-slip on template upload is prevented
- Mail goes out over STARTTLS or implicit TLS unless the operator explicitly
  configures `HOLZCLOUD_SMTP_TLS=none`, and header values are stripped of line
  breaks

Payment is optional and goes through one provider, Payrexx, and only when
`HOLZCLOUD_PAYREXX_INSTANCE` and `HOLZCLOUD_PAYREXX_SECRET` are both set; without
them the shop offers invoice and prepayment, and the two payment routes answer
404. This is what the program does with it, and what it does not:

- The customer is redirected to Payrexx's own page and comes back. Card and
  account data never reach this server. The API key lives in the environment,
  not in the database or its backups.
- The return address (`/zahlung/zurueck/<token>`) carries the order's private
  token, not its number. The notification address (`/zahlung/payrexx`) is open
  to the internet and has no shared secret, so **nothing in a notification is
  believed**: the one thing read from it is the gateway id, and the provider is
  then asked directly over the API. A forged notification can cause one lookup.
- A verdict is written to an order only if it is still open or its earlier attempt
  failed, only if the gateway is the one recorded for that order, and for "paid"
  only if amount and currency match the order. A payment already settled or a
  refund entered by hand is not overwritten by a late or replayed message.
- What is not verified: the program does not check a signature on the
  notification itself (it asks the provider instead), and the API signature
  scheme is written against the published description and tested against a
  stand-in, not against the live service.

A way around any of these is exactly what I would like to hear about.

## Verifying a release

Every release carries, beside `holzcloud-linux-amd64`, its checksum
(`holzcloud-linux-amd64.sha256`), a software bill of materials
(`holzcloud-linux-amd64.spdx.json`, SPDX 2.3: every Go module, the Go toolchain,
htmx and the theme fonts the binary contains, with versions and licences),
`THIRD-PARTY-NOTICES.txt` and, from the release after 0.1.7, `LICENSE`, `NOTICE`
and `LicenseRef-holzcloud-Brand.txt` (the licence of the name and the mark). The
release workflow also signs attestations through
GitHub: build provenance for the binary and the SBOM, and the SBOM itself as an
attestation of the binary. Both signed attestations are attached to the release
as well, as `holzcloud-linux-amd64.intoto.jsonl` (one Sigstore bundle per line).

From the release after 0.1.7 the bundled plugins are attached too, as one `.zip`
each, with their checksums in `holzcloud-plugins.sha256`
(`sha256sum -c holzcloud-plugins.sha256 --ignore-missing`). The build provenance
covers them: `gh attestation verify suche.zip --repo holzcloud/holzcloud-cms`.

That the download is intact:

```sh
sha256sum -c holzcloud-linux-amd64.sha256
```

That it was built by this repository's release workflow, from the commit the
release names (needs the [GitHub CLI](https://cli.github.com/)):

```sh
gh attestation verify holzcloud-linux-amd64 --repo holzcloud/holzcloud-cms
```

The same check against the attached bundle file, without asking GitHub for the
attestations (gh still fetches Sigstore's trusted root):

```sh
gh attestation verify holzcloud-linux-amd64 \
  --bundle holzcloud-linux-amd64.intoto.jsonl \
  --repo holzcloud/holzcloud-cms
```

The container image carries a provenance attestation for its digest, stored
beside it in GHCR:

```sh
gh attestation verify oci://ghcr.io/holzcloud/holzcloud-cms:<version> --repo holzcloud/holzcloud-cms
```

Releases made before these attestations were introduced have none; for them
the checksum is all there is.
