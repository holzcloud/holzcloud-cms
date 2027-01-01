<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# AI access

> **This is the headline feature.** holzcloud-CMS is built to be run by an AI
> assistant. About 140 MCP tools cover what the admin does: pages and blocks,
> translations, media, menus, design, SEO and the shop. In Claude or ChatGPT you
> enter the address `https://your-site/ai` and agree once (OAuth); nothing else
> to install. New pages are always drafts and every change, to a page's own
> fields too, is kept as a version, so
> an assistant can be handed a website without being handed the last word.

An operator can connect their own AI assistant to the running CMS and write
content with it. The direction matters: **this server never calls an AI.** There
is no provider credential here, nothing is fetched at runtime, and the rule that
nothing comes from third parties while the program runs is untouched. The
assistant runs wherever the operator runs it, and signs in from outside.

## The endpoint

The protocol is MCP — the one Claude, ChatGPT and the editors speak: JSON-RPC 2.0
at `POST /ai`, authenticated with `Authorization: Bearer <key>`.

The address sits outside CSRF protection and outside the session, because no
browser signs in here; a form cannot set that header, so the gap CSRF otherwise
protects against does not exist.

## Keys

A key has one of three levels:

| Level | May | Where it is made |
|---|---|---|
| `read` | read everything the key's website(s) hold, [customers in orders](#customers-in-orders) apart | admin (*AI access*) or command line |
| `content` | also write: pages, media, menus, design, shop … | admin (*AI access*) or command line |
| `admin` | also manage the installation: users, keys, plugins, languages, brand | **command line only** |

A key is visible exactly once — only its SHA-256 digest is stored, the same
discipline as for an invitation link. A `read` or `content` key is valid for all
websites or for one; an `admin` key always reaches every website, because a user
or a plugin belongs to the installation and not to one site. Keys may expire.
When a key was last used is shown in the list; that is the trace by which you
notice a key being used you did not expect.

A key is not bound by any person's publishing right
([rights per person](security.md#rights-per-person)): it belongs to no person,
and only an administrator can issue one — on the command line, under *AI access*
or by saying yes on the OAuth consent screen. A `content` key may publish.

### Customers in orders

Who placed an order is a permission of its own, beside the level. It is off by
default for every key, an `admin` key and every key issued before this
permission existed included, and it cannot be added to an existing key: issue a
new one. It is granted on the *New key* form, on the OAuth consent page or with
`holzcloud ai key create -customer-data`; no tool grants it.

Without it `list_orders` and `get_order` give the number, the status, the
payment and the totals, and `get_order` the lines, the tax per rate and the
mails with their kind and state — but no name, e-mail address, postal address,
phone number or note, and for a mail neither recipient nor subject nor the mail
server's error text, only that it failed. The answer says that the customer is
withheld (`TestCustomerDataNeedsItsOwnPermission`). `key_info`, `list_ai_keys`,
the key list and `holzcloud ai key list` show which keys have it. An assistant
that runs at a provider passes what it reads on to that provider.

The permission governs the order tools. `get_mail_status`, which only an admin
key has, repeats the mail server's last error word for word, and such a refusal
may name the address it refused.

### Without the web interface

Everything can be done without ever signing in to the admin. On the server:

```bash
holzcloud ai key create -name "Claude on my laptop" -level admin
holzcloud ai key list
holzcloud ai key revoke 3
```

`create` prints the key once. From there the assistant can create websites,
invite people, issue further `read` and `content` keys and everything else the
admin can do. An `admin` key is never issued through the connection itself and
never on a screen: whoever holds the server holds the installation anyway, and
nobody else should be able to mint one. `-website <id>` limits a key to one
website, `-days <n>` lets it expire.

Issuing a key in the admin is one of the actions that ask for the password again
— see [security](security.md#the-password-again-before-the-irreversible).

## Claude and ChatGPT: signing in with OAuth

The hosted assistants — Claude in the browser and the app, ChatGPT — do not
take a pasted key. They connect to an MCP server only through OAuth, and since
2.8 this server speaks it:

1. In the assistant, add a custom connector with the address `https://<host>/ai`.
   Leave *OAuth Client ID* and *OAuth Client Secret* empty.
2. The assistant is refused once, reads `/.well-known/oauth-protected-resource`
   and `/.well-known/oauth-authorization-server`, registers itself at
   `/oauth/register` and opens `/oauth/authorize` in the browser.
3. That address leads to the consent page, `/admin/ai/verbinden`. Sign in if
   needed (the page is remembered through password and second factor), confirm
   the password, and choose the website and the rights, and whether the
   assistant may see the [customers in orders](#customers-in-orders) (off unless
   ticked; the assistant's link cannot tick it). *Connect* sends the browser back
   to the assistant.
4. The assistant exchanges the code at `/oauth/token` for a `content` or
   `read` key and uses it like any other.

With `HOLZCLOUD_ADMIN_HOST` set, the assistant's address and the upload links
are on that host only (`https://<admin host>/ai`); on any other host they are a
404. After moving to it, change the address in the assistant: a pasted key keeps
working at the new address, an OAuth connection agrees once more. See
[Admin host](../deploy/DEPLOY.md#admin-host).

What it receives is a row in the key list like a key issued by hand, marked
*signed in itself*. The key lasts an hour and the assistant renews it with a
refresh secret that is replaced on every use; revoking the row ends both.
A connection unused for ninety days no longer renews.

A refresh secret works once. When a replaced one is presented again, however
many renewals later, somebody holds a copy of it, and the server ends the whole
connection: the row disappears from the key list, its key and its current
refresh secret stop working, and the activity log shows `ai_key.revoke` with the
name of the key. Connect the assistant again. The same happens when a client
renews twice in parallel with one secret, or repeats a renewal whose answer got
lost: there is no grace period.

Only what these clients need is implemented: dynamic client registration
(RFC 7591), the authorization code grant with PKCE — `S256` only — refresh
tokens, and the metadata documents (RFC 8414, RFC 9728). There is no implicit,
password or client-credentials grant: each of them would be a way to a key
without an administrator saying yes on a screen. An `admin` key is never issued
this way.

Registration is open, which is what dynamic registration means. A registered
client can do nothing until somebody agrees; registrations nobody agreed to are
removed after a day, and at most 200 wait at once — when a new one arrives then,
the oldest of them makes room, never one that has a key or a code about to be
exchanged. One network (an IPv4 address or an IPv6 /64) may register 10 times an
hour and the block around it (/24, /48) 30 times; past that the answer is `429`
with `Retry-After`. Behind a reverse proxy
[`HOLZCLOUD_TRUSTED_PROXIES`](configuration.md) has to name the proxy for this
limit to apply: without it every request seems to come from the proxy, and no
per-network limit is counted at all. A redirect address must be `https`, or
`http` on the loopback interface for a desktop client, and is compared as a
whole string.

The consent page names the host the browser returns to, and that is what to
check: the client's name is whatever it chose to call itself.

## Tools

Since 2.7 the connection can do everything the admin can — about 140 tools. An
assistant asks for the list (`tools/list`) and gets exactly the tools its key may
use: a `read` key sees no writing tool, a `content` key no admin tool, and a call
past that is refused anyway.

Whatever an assistant does, it does through the same code as the admin screens:
the same address rules, the same versions, the same validation, the same upload
checks, the same activity log — where a screen does more than one store call,
the tool calls the very function the screen calls (`internal/admin/ops*.go`).
Every change appears in the activity log under `KI: <name of the key>`. Rules on
top:

- **Anything new is always a draft.** Publishing happens only through its own,
  explicit call.
- **Changing is not publishing.** A published page stays published, a draft stays
  a draft, and the previous state is kept as a version and can be brought back.
- **Deleting needs `confirm: true`.** Every tool that removes something refuses
  without it.
- **Unknown parameters are refused.** A misspelt argument is an error that names
  it, never a silently ignored value.
- **Files arrive as bytes, never as an address to fetch.** Small ones come as
  base64 in the call (`upload_media`, `upload_template`, `install_plugin`, a
  logo); anything larger than a few kilobytes goes into the media library
  through `create_upload_link`, which the assistant's machine sends the file to
  directly. The server never fetches a URL.

| Area | Tools |
|---|---|
| Websites & design | `list_websites` `get_website` `update_website` `create_website`\* `delete_website`\* `add_domain`\* `remove_domain`\* `set_primary_domain`\* `launch_checklist` `translation_matrix` `seo_report` `list_templates` `activate_template` `upload_template`\* `delete_template`\* `get_template_spec` `get_design` `set_design`\* `reset_design`\* `get_wording` `set_wording` |
| Pages | `list_pages` `read_page` `search_pages` `create_page` `update_page` `publish_page` `get_page_settings` `set_page_slug` `set_page_kind` `set_page_terms` `set_page_seo` `set_page_schedule` `set_page_protection` `list_block_kinds` `get_page_blocks` `set_page_blocks` `insert_block` `list_revisions` `read_revision` `restore_revision` `label_revision` `duplicate_page` `list_translations` `create_translation` `create_share_link` `set_review` `bulk_pages` `list_trash` `trash_page` `restore_page` `purge_page`\* |
| Media & albums | `list_media` `get_media_library` `list_media_collection` `get_media` `upload_media` `create_upload_link` `update_media` `set_media_focus` `crop_media` `restore_media_original` `delete_media` `list_albums` `get_album` `create_album` `rename_album` `delete_album` `add_album_images` `update_album_image` `remove_album_image` `move_album_image` |
| Structure | `list_menus` `get_menu` `create_menu` `update_menu` `delete_menu` `list_terms` `rename_term` `delete_term` `list_snippets` `get_snippet` `create_snippet` `update_snippet` `delete_snippet` `list_values` `get_value` `set_value` `delete_value` `list_redirects` `create_redirect` `delete_redirect` `check_links` `list_fields` `create_field`\* `update_field`\* `delete_field`\* `move_field`\* `list_kinds`\* `create_kind`\* `update_kind`\* `delete_kind`\* `move_kind`\* `manage_block_kinds`\* `create_block_kind`\* `update_block_kind`\* `delete_block_kind`\* `move_block_kind`\* |
| Shop | `shop_overview` `list_products` `get_product` `create_product` `update_product` `delete_product` `list_orders` `get_order` `set_order_status` `recheck_payment` `resend_order_mail` `get_shop_settings`\* `update_shop_settings`\* |
| Privacy | `get_processing_record` |
| Installation | `key_info` and, admin keys only: `list_users` `get_user` `invite_user` `update_user` `create_password_reset_link` `create_invitation_link` `end_user_sessions` `disable_user_two_factor` `delete_user` `list_ai_keys` `create_ai_key` `revoke_ai_key` `list_plugins` `install_plugin` `enable_plugin` `disable_plugin` `set_plugin_websites` `remove_plugin` `get_mail_status` `retry_mail` `send_test_mail` `list_languages` `install_language` `remove_language` `get_branding` `update_branding` `read_activity_log` |

\* admin key only — the same split as the admin, where these screens are for
administrators.

Values are one line of plain text per website, named in page text and in a
product's description as `[[wert:key]]` and resolved at delivery, so
`set_value` reaches every page and product that names the key without saving
it. `delete_value` refuses a value a page, product or snippet still names, and
says which; `list_values` and `get_value` list the products apart from the
pages, under `products`. A placeholder in a page title, a description for
search engines, an own field of a page or a snippet, a product's title or
subtitle or a menu entry is not resolved; `list_values` names each one under
`outside_text`, with `where` set to `title`, `description`, `field`,
`snippet-field`, `product-title`, `product-subtitle` or `menu`.

The legal frameworks a website follows are a setting like any other:
`get_website` answers `legal_frameworks` as a comma-separated list of `eu`,
`ch`, `uk` and `us` (`eu,ch` for a new website, empty for none), and
`update_website` takes the same. Given, it replaces the whole set — pass every
framework that applies, not only the one to add; left out, the set stays as it
is. An unknown name is dropped and the order is made canonical, and the answer
lists under `adjusted` what was not stored as given. `launch_checklist` carries
the legal items of the admin's card: whether a framework is chosen, and whether
the imprint, the privacy page and, with `us`, the Do Not Sell or Share page are
published and linked in the footer menu, each with a hint naming the law of the
first chosen framework ([security](security.md#legal-frameworks-the-privacy-page-and-the-imprint)).
Opt-out requests are personal data a visitor gave to the website, and no tool
reads, lists or describes them; they are on the admin's Opt-outs screen only
(`TestOptOutsAreNotOnMCP`).

`get_processing_record` reads a website's record of processing activities
(GDPR Art. 30, FADP Art. 12) exactly as the admin's Settings → Privacy →
Record of processing screen generates it: the controller, one activity per
processing with purpose, data subjects, categories of data, legal basis,
recipients, transfers and retention, the security measures and each
framework's exemption. It takes the website and, optionally, `lang`; left out,
the texts are in the website's main language. What the program cannot know —
hosting and mail provider, the server's country, a data protection officer, TLS
at the proxy — comes back marked as to be filled in. The record describes the
website and holds nobody's data, so every key with access to the website may
read it. The Privacy screens have no tool: searching by address, the access
export and the printable answer, correction, erasure and the privacy requests
stay in the admin, where somebody has checked who is asking
(`TestNoToolReturnsAPersonsData`). An order's customer is shown only to a key
with the [permission to see customers](#customers-in-orders)
(`TestCustomerDataNeedsItsOwnPermission`).

`create_ai_key` issues `read` and `content` keys only; `revoke_ai_key` refuses
the key that calls it, so an assistant cannot cut its own connection halfway
through a task.

### Large files: upload links

A file inside a tool call is text the model has to write out: a 200 KB
screenshot is 270 000 characters of base64. In practice an assistant then
shrinks the picture until it fits, and the website gets blurry images nobody
chose. `create_upload_link` avoids that.

It takes `website`, `file_name` and, optionally, `alt_text` and `caption`, and
answers `upload_url`, `method`, `expires_at`, `max_bytes` and a ready `example`
line for curl:

```
curl --fail --upload-file 'hof.png' 'https://admin.example.ch/ai/upload/<secret>'
```

The file is sent raw with `PUT` (`POST` is accepted too) to
`/ai/upload/<secret>`. Like `/ai`, that address sits outside CSRF protection and
outside the session; the secret in it is the only credential. It is 256 random
bits, kept only as a hash and only in memory, valid once and for 15 minutes; at
most 200 links are open at a time, and a restart forgets them — the assistant
simply asks for a new one. The key that opened the link is read again when the
file arrives. The file then goes through the same intake as `upload_media`: the
same checks, the same activity entry, the same answer.

| Answer | When |
|---|---|
| 201 | the file is stored; the body is the stored file, as `upload_media` answers |
| 403 | the key was revoked, made read-only or narrowed to another website since the link was opened |
| 404 | the link is unknown, was used or has expired — one answer for all three |
| 405 | another method than `PUT` or `POST`; the link stays valid |
| 413 | the body is larger than the larger of the media and video limits |

An operator behind a reverse proxy has to let `PUT` and bodies of that size
through to `/ai/upload/`, as the proxy already does for the admin's upload form.

## The vocabulary changed in 2.0

*Version numbers such as 1.x, 2.0 and 2.7 on this page belong to the earlier count. The numbering started again at 0.0.1; see the [changelog](../CHANGELOG.md).*

Up to 1.x every tool name, every argument and every answer key was German:
`seite_anlegen`, `"titel"`, `"zustand": "entwurf"`. Since 2.0 they are English —
`create_page`, `"title"`, `"status": "draft"` — for the same reason the template
contract is: the words a machine reads are part of the codebase, not part of what
an operator writes.

This is a **breaking change**. A stored prompt or a script that names a tool or
an argument by its German name stops working, and says so: the server answers
`there is no tool "seite_anlegen"` rather than doing something unexpected. An
assistant that asks for the tool list — which is how MCP is meant to be used —
notices nothing at all.

What did **not** change is anything an operator typed: a field key stays
`preis`, a content type stays `produkt`, and a field kind stays `mehrfachauswahl`
in the answer of `list_fields`. Those are values in the database, not vocabulary
of the protocol.
