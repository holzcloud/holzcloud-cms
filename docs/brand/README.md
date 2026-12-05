<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# The mark

**Wood plus element.** A wooden plank carries each project's element: the
holzcloud projects share the plank and differ in what stands on it. For this
CMS it is a mint cloud with round annual rings cut into it, the cloud and the wood
of the name in one figure, standing on the plank that ties it to its siblings
(holzcloud itself carries a cloud-crowned tree).

| File | Use |
|---|---|
| `holzcloud-mark.svg` | the standalone mark, mint cloud on the plank, for a dark ground: README, project page, anywhere it stands on its own |
| `holzcloud-mark-indigo.svg` | the same mark with the cloud in indigo and the rings in paper, from before the admin took the mint; kept for material that already uses it |
| `holzcloud-tile.svg` | the mark inside a rounded square on ink: app icons, avatars |
| `banner.png` | the banner at the top of the repository's README, 3200×800: mark, name, the row of what it is with *AI over MCP* first and filled, the editor on a slightly turned screen and a Claude request over it |
| `holzcloud-social.png` | the card GitHub shows when the repository is shared (Settings → Social preview), 2560×1280 |

The admin's own tab icon is `cmd/holzcloud/assets/favicon.svg`, which is the
tile: the ink square keeps the mint and the wood readable on a light tab bar as
well as on a dark one. Inside the admin the mark stands inline
(`cmd/holzcloud/templates/admin/brand_mark.html`): free on the dark top bar, and
as the tile on the sign-in screens. An installation that sets its own name or
letter under *Brand* shows its letter instead.

The admin's accent is the same mint: `#8FD0BA` unchanged in dark mode, with ink
text on its fills, and darkened to `#1F6F5A` in light mode so that it reads as
text on white and carries white text (6.0 : 1). The ratios are written beside
the tokens in `admin.css`.

## Rules

- **The plank is the same in every project.** Its colours are fixed:
  `#C98B4F` for the board, `#E0A869` for the lit top edge, `#9B6534` for the
  grain and the knot. Only the element above it changes colour.
- **Four round rings, low in the cloud.** The rings are circles drawn in the
  ground colour on top of the cloud and clipped to it, centred below the
  cloud's middle so that the outer two run out at its edge like the rings of a
  sawn log. They were three flattened ellipses until 0.0.16; round ones read as
  growth rings at every size, where the ellipses read as a target.
- **Do not outline the cloud or the plank.** A stroke around either doubles the
  edge and thickens at small sizes.
- **Clear space** of half the mark's height on every side.
- **The banner and the social card are the mark on ink**, the name in Manrope,
  the typeface the shipped themes carry, and a row of what the program is. The arrangement
  is shared with the sibling projects, so the repositories read as one family. Both are rendered from the HTML in `src/` (`banner.html`, `social.html`, shared
  `common.css`) with the
  theme's own `manrope-latin.woff2` embedded and screenshotted at twice the
  size GitHub shows them; they are pictures in the repository, never something
  the program loads.

Colours: mint `#8FD0BA` on ink `#0B1411` (light-mode accent `#1F6F5A`), the
former indigo `#4F3ED1` with paper `#F6F4FF`, and the plank as above.

The chat window in both pictures is drawn, not a screenshot of a real client,
and names Claude because that is the client people know from the protocol this
program speaks. The name belongs to its owner; neither picture claims any
connection, and [NOTICE](../../NOTICE) says so in full.

An operator can replace the mark for their own installation under *Brand* in the
admin — see [security](../security.md#the-brand-of-the-admin) for why an uploaded
SVG is checked rather than cleaned.

## Licence

The files in this directory, apart from this README, are not under the AGPL.
They are under
[LicenseRef-holzcloud-Brand](../../LICENSES/LicenseRef-holzcloud-Brand.txt);
[TRADEMARKS.md](../../TRADEMARKS.md) says in plain words what that allows.
