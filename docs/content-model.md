<!--
SPDX-FileCopyrightText: 2026 holzcloud.ch
SPDX-License-Identifier: AGPL-3.0-only
-->
# Content model

A page has a title, an address and text. Everything beyond that — what a page of
*this* website is made of — is defined per website, in the admin, without a new
build of the program.

- [Fields](#fields)
- [Sections and conditions](#sections-and-conditions)
- [References to your own pages](#references-to-your-own-pages)
- [Repeatable groups](#repeatable-groups)
- [Content kinds](#content-kinds)
- [Block kinds](#block-kinds)
- [Snippets](#snippets)
- [Values](#values)
- [The opt-out widget](#the-opt-out-widget)
- [The request form](#the-request-form)

## Fields

Under **Fields**, each website decides what else belongs on a page.

| Kind | For |
|---|---|
| Short text | a name, a quantity, a variety |
| Long text | several lines without formatting |
| Code | several lines, shown exactly as typed — never through the Markdown renderer |
| Number | a price, a weight, a vintage |
| Range | a number between two bounds, as `<input type="number">` with `min`, `max` and `step` |
| Date | a day, without a time |
| Time | a time, without a day — deliberately separate from Date, because "not filled in" and "midnight" are two different facts |
| Yes/no | available, sold out |
| Choice | a list of possibilities, one of them |
| Multiple choice | the same list, any number of them, as checkboxes |
| Image | an image from this website's media library |
| Link | one of your own pages or a foreign address |
| Reference | a page of this website, picked rather than typed — see below |
| Label | one of this website's labels, picked rather than typed; the page always shows the current name |
| Group | several fields, filled in more than once — see below |
| Section | no input, but a heading above the fields that follow |

A field applies to pages, to posts, to both — or to exactly one of your own
content kinds. A price belongs on a product, an author on a post; asking for
both everywhere makes the form longer without making it do more.

The **key** is derived from the label once and then fixed. It is the name the
theme addresses the field by and the name every stored value sits under; if it
changed with the label, everything filled in would silently disappear after each
rewording.

In a theme, fields are reachable two ways:

```gotemplate
{{/* by name — for a theme written for this one website */}}
{{ with .Page.Fields.preis_pro_kilo }}<p class="preis">CHF {{ . }}</p>{{ end }}
{{ if .Page.Fields.direkt_bestellbar }}<p>Direct from the farm</p>{{ end }}

{{/* as a list — for a bundled theme that cannot know the names */}}
{{ range .Page.FieldList }}<dt>{{ .Label }}</dt><dd>{{ .Text }}</dd>{{ end }}
```

Values arrive typed: a number as a number (and printed the way it was typed), a
date as `*time.Time` for `formatDate`, a yes/no as `bool`, an image as a struct
with address, alt text and focal point — or `nil` when the image was deleted. A
group arrives as a list of rows, each row with its own fields. Every bundled
theme prints the list below the text; a theme of your own decides for itself.

Validation happens on save, and identically everywhere: in the admin, on import,
and over the AI endpoint. A price that is not a number is refused; a choice that
is not in the list likewise, even if somebody bypassed the `<select>`. For a
group the row number is in the message: "Price tiers, row 2: price must be a
number."

A deleted field does not take its values with it. They stay on the pages until
those are next saved — if you deleted one by mistake, create it again.

## Sections and conditions

Twenty fields in a row are a wall. Two things turn that into a form somebody
fills in.

A **section** is a heading between fields — itself a field, only one without an
input. Everything below it belongs under that heading until the next section.

A **condition** reveals a field only once another one is filled in: *offer
price* only once *on offer* is ticked. While the field is not shown:

- it is **not required**, even if it is a required field,
- the theme does **not output it** — neither under its key nor in `.FieldList`,
- **its value stays.** A checkbox unticked by accident costs nobody their input;
  tick it again and everything is back.

Showing and hiding in the browser is pure CSS, like everything else here. That
decides what a condition can do: **filled in or not**, and nothing more. Testing
for a particular value would need a stylesheet per website — a second place where
the same rule lives, and which would drift. For the same reason a condition
cannot be hung on every field: the browser cannot tell whether a date is filled
in. The form only offers the fields where it works, so nobody has to know the
rule.

The server checks a second time anyway, with the same function for admin, import
and AI access. A browser without `:has()` therefore shows one field too many at
worst, and never a wrong result.

## References to your own pages

A link is a typed address. It goes nowhere the moment somebody renames the
target, and nobody notices. A **reference** is a choice from your own stock
instead:

```gotemplate
{{ with .Page.Fields.gehoert_zu }}
  Belongs to <a href="{{ .URL }}">{{ .Title }}</a>
{{ end }}
```

What is stored is the page, not its address. Everything else follows from that:

- **Renaming does no harm** — the reference still points at the same page, under
  its new address.
- **Title and address are always current**, because they are fetched at serving
  time rather than copied at picking time.
- **A draft stays a draft.** If a reference points at an unpublished, deleted or
  password-protected page, the theme sees *nothing* — a `{{ with }}` simply
  leaves the block out. The editor says so beforehand: "This page is not
  published."
- **In an export the address travels**, not the number. A reference to a page
  that only appears later in the archive still finds its target after import.

For several targets: a **group** with a reference in it — then the order is
fixed too, and the arrows change it.

## Repeatable groups

A single field is enough for one price. It is not enough for opening hours, team
members or a price tier. That is what the **group** kind is for: create it,
decide what a row is made of, then fill it in the editor as often as there are
rows.

Exactly one level — a group inside a group is refused. Nesting costs an editor
that calls itself and a form nobody can find their way around.

*Add row*, *Remove* and the arrows are ordinary submit buttons: the server
rebuilds the form. Like the block editor, it works without a line of JavaScript.

```gotemplate
{{ range .Page.Fields.preisstaffel }}
  from {{ .ab_menge }} {{ .einheit }}: CHF {{ .preis }}
{{ end }}
```

## Content kinds

A website comes with two kinds: the **page**, which stands on its own, and the
**post**, which sits in the archive by date. Anyone keeping products, events,
recipes or animals has a third thing, and otherwise makes do by keeping it as a
page and telling them apart in their head.

Under **Content kinds** each website creates its own:

| Setting | For |
|---|---|
| Name (singular) | appears on the buttons: "New product" |
| Plural | appears above the list and in the filter |
| Key | for the theme; derived from the name and then fixed |
| Listing page | the address under which all entries are listed — `/shop`. Leave empty for a kind without one |
| Sorting | newest first, or by title |

The kind is then everywhere it belongs: in the editor's choice, as a column and
filter in the list, as a target for a field ("applies to products only"), as a
public listing and in the sitemap.

```gotemplate
{{/* the listing page uses list.html, like the archive */}}
{{ range .Archive.Entries }}<h2><a href="{{ .URL }}">{{ .Title }}</a></h2>{{ end }}

{{/* on an entry: .Page.Kind is the key, empty for page and post */}}
{{ if eq .Page.Kind "produkt" }}<p>CHF {{ .Page.Fields.preis }}</p>{{ end }}
```

Two things a kind deliberately does **not** change:

- **The addresses.** A product lives at `/large-wool-pack`, not at
  `/products/large-wool-pack`. Giving a kind or taking it away therefore breaks
  no link.
- **The stock.** Remove a kind and its entries stay, still carrying its key. If
  you removed it by mistake, create it again.

Export, import and AI access all carry the kind.

## Block kinds

The block editor comes with nine kinds — text, image, image and text, gallery,
cards, quotation, call to action, video, rule. Image and text can place the
image to the left or right of the text (left by default) or above or below it;
on a narrow screen left and right become above. A tenth used to mean a new
version of the program. Under **Block kinds** each website creates its own:

1. **Create the kind** — a name ("Repair step") and a hint. The key comes from
   the name and is then fixed.
2. **Decide its fields** — the same kinds as on a page: text, long text, number,
   date, yes/no, choice, image, link.
3. **Use it** — the kind sits behind the built-in ones in the editor's menu.

In the theme it arrives as markup you address with CSS:

```html
<div class="hc-block hc-eigen hc-eigen--rezeptschritt hc-ja--hervorheben">
  <p class="hc-eigen__zeile hc-eigen__zeile--nummer">Step 1</p>
  <div class="hc-eigen__text hc-eigen__text--anleitung"><h3>Start the dough</h3>…</div>
  <figure class="hc-eigen__bild hc-eigen__bild--bild"><img …></figure>
</div>
```

Three rules explain the rest:

- **A long text is output as Markdown.** That is the way to a heading or a list
  inside a block — and the reason no hand-written template is needed.
- **A yes/no outputs nothing**, it sets `hc-ja--key` on the block. With that the
  theme makes the same block emphasised or ordinary.
- **There is no reference here.** A reference follows a rename; a block is turned
  into HTML once and for all when the page is saved and could not keep that
  promise. A link says what it is.

There is deliberately no per-kind HTML template: that would be a templating
language in a text box, and therefore a way to bring a `<script>` onto a page
through the front door. The whole program rests on the promise that no such way
exists.

Export and import carry the kinds with their fields — and the blocks on the
pages with them. An image inside one travels as a file name, not as a number, and
the page is set again on the other machine.

## Snippets

Snippets are reusable blocks — an address, opening hours. A
`[[snippet:key]]` in the page text is replaced at serving time, not at saving
time, so a change happens in exactly one place. A theme can place a snippet
itself with `{{index .Site.Snippets "key"}}`.

## Values

A value is a short text a website keeps once and its pages name inside a
sentence: a version number, a phone number, a price. It is kept on the Values
screen (Settings → Values, beside Snippets) and written into the text of a page
as `[[wert:key]]`:

```text
Alpha [[wert:version-holzcloud-cms]]: what is new
[Release notes](https://github.com/holzcloud/holzcloud-cms/releases/tag/v[[wert:version-holzcloud-cms]])
```

**What a value is.** A key — lower-case letters, digits, `-` and `_`, at most
60 bytes, not starting or ending with `-` or `_` — and one line of plain text,
at most 400 bytes, without a square bracket (`[` or `]`: a bracket in a value
could complete a placeholder with the brackets beside it, and the visitor would
read it raw) and without an invisible character — no line or paragraph
separator, no right-to-left override or other bidi control, no zero-width
space or joiner, no byte order mark. The text is never Markdown and never HTML: it is escaped
wherever it is put, so an angle bracket stays an angle bracket. It is the same
in every language of the website; words that differ by language belong in the
page text or in the wording catalogue. A key cannot be renamed once the value
exists, because every sentence naming the old key would go empty.

**Where it works.** In the text of a page: prose, headings, list items, inline
code, link addresses (percent-encoded there, and unable to change the address's
scheme or host), raw HTML in blocks, inside a snippet that the page places, and
in the description of a shop product (and the product's summary in the
catalogue).
The summary built from that text when the excerpt is left empty keeps the
placeholder, so the value shows in it too — in listings, the feed and, when no
description for search engines was typed, in the page's description — and
follows a change like the page does.

**Where it does not.** Page titles, a description for search engines that you
type yourself, the website's own fields of a page or a snippet, a product's
title and subtitle, and menu entries show the placeholder as it is written. An
own field is not the page's text: it may be a date, a choice or an address, and
the theme decides where it is printed. The Values screen lists every such place in its
card "Not replaced here", linked to where it can be changed; the SEO check
reports it for a page.

**When it changes.** The text is put in when the page is delivered, not when
it is saved. Changing a value changes the next response of every page that
names it, without saving any of them, and moves the page's Last-Modified so a
browser holding an old copy fetches the new one.

**An unknown key** shows nothing — never the raw marker. The Values screen lists
it in its card "Used but not defined" with the pages that name it, linked to
their editor; the SEO check reports it as well.

**Deleting.** A value that any page (draft or published, any language, not the
wastebasket), product or snippet still names is not deleted. The refusal names them;
remove the placeholders first, then delete.

**Who may change it.** Creating, changing and deleting a value needs the
publishing right, because a value is online the moment it is stored. Without
it the Values screen is read-only. Over the assistant connection the tools
`list_values`, `get_value`, `set_value` and `delete_value` follow the key's
level, as the snippet tools do.

**Escaped brackets are still a placeholder.** What counts is the page as it is
delivered, not how the Markdown spells it: `\[\[wert:key\]\]` or
`&#91;&#91;wert:key]]` renders as `[[wert:key]]` and is replaced like any other
placeholder. The Values screen, the delete refusal and the SEO check read the
stored page as well as its source, so they count it too — and a typed excerpt
as well. The percent-encoded spelling `%5B%5Bwert:key%5D%5D` is a placeholder
only inside a link address; in prose it stays the text you typed.

**A placeholder at the start of a link address.** Start a relative address
with `/` or a folder: `[Release](/releases/v[[wert:v]])` or
`[Release](releases/v[[wert:v]])` work, `[Release](v[[wert:v]])` does not. The
colon in `wert:` would stand in the first part of the address, where it reads
as the start of a scheme like `https:`, and the link is saved without an
address. A leading dot alone is not a folder: `./v[[wert:v]]` works,
`.v[[wert:v]]` does not. The same holds for a reference definition
(`[Release]: v[[wert:v]]`) and for `href` or `src` in raw HTML. The SEO check
reports each of them ("Value at the start of a link address").

**A bracket after a placeholder.** `[[wert:v]](beta)` is read as a Markdown
link. Put a space after the placeholder when a bracket follows it:
`[[wert:v]] (beta)`. The page editor says so under "Insert a value".

**Search.** The site search finds a page by the words its author wrote, not by
a value's text: the index holds the visible text of the page, where the
placeholder still stands. Since 0.1.13 HTML comments, script and style bodies
and attribute values (an address, a `title`, an `alt` text) are not indexed, so
a search finds only what a visitor can read on the page.

## The opt-out widget

`[[widerspruch]]` in the text of a page places the opt-out widget of a website
that follows US law (Settings → General, "Legal frameworks", United States):

- a status line saying whether the visitor's browser sends the Global Privacy
  Control signal — "Opt-Out Request Honored" when it does;
- a form that takes a request not to sell or share personal information:
  name, e-mail address and a note, each optional, without an account and
  without a cookie. What it stores and where the operator reads it is in
  [security](security.md#opt-out-requests).

It is drawn when the page is delivered, not when it is saved, because the
status line depends on the request. It speaks the page's language (English
on a Spanish or Romansh page) and is styled by the theme's contact-form classes
(`.contact-form` and its parts), which every shipped theme already has, so it
looks like the contact form a visitor knows from the same website. It uses no
script.

**On a website without the United States** among its frameworks it shows
nothing — neither the marker nor a form — and the form's address answers 404.
A page that loses US keeps its text and loses only the form.

**Where it works.** On a line of its own, where the paragraph goes with it, or
inside a sentence. A marker typed into a link address or another attribute is
removed, not expanded (`marker.OnlyInText`). One widget per page: a second
marker shows nothing. A feed entry and what a plugin reads get no form, and
never the marker (`withoutOptOut`).

**The Do Not Sell or Share page** that the Legal pages card creates carries the
marker already, alone on its line, below the paragraph that introduces the
form ([security](security.md#global-privacy-control-and-the-do-not-sell-or-share-page)).
Any other page may carry it too.

**Caching.** The page that holds the widget answers with `Vary: Sec-GPC`, so a
shared cache keeps the two status lines apart; every other page is the same
with and without the signal and does not name it (`optoutVary`).

**In the preview** the editor's pane and the themed preview show a dashed box
where the widget goes, saying what visitors see there, or that they see
nothing on a website without US (`expandOptOutPreview`). The real widget needs
the visitor's request, and its form posts to the public site.

## The request form

`[[datenanfrage]]` in the text of a page places the form through which a
visitor asks about their own personal data, on **every website**, whatever law
it follows — the right of access is in all four frameworks:

- what they ask for: a copy of their data (access), a correction, or the
  erasure;
- the e-mail address the request is about, which is required;
- a name and a note, which are not.

There is no account and no cookie. What the form stores, how it is guarded and
where the operator answers it is in
[security](security.md#the-request-form) (`expandDataRequest`,
`HandleDataRequest`).

**The answer never shows data.** Whatever address was typed, the visitor reads
the same sentence — the request is recorded, and the operator answers it after
checking that it is theirs. Nothing about any person ever appears on the page,
so the form cannot be used to learn whether somebody is a customer
(`TestARequestIsStored`). The answer itself comes from the operator, by the
way the request page describes.

It is drawn when the page is delivered, because the form carries a time stamp
signed for that answer, and the page is never answered with an old copy
(`TestTheRequestPageIsNeverAnsweredWithAStaleStamp`). It speaks the page's
language (English on a Spanish or Romansh page), uses no script, and is styled
by the theme's contact-form classes (`.contact-form` and its parts, the choice
field included), which every shipped theme has.

**Where it works** is the opt-out widget's rule: on a line of its own, where
the paragraph goes with it, or inside a sentence. A marker typed into a link
address or another attribute is removed, not expanded. One form per page: a
second marker shows nothing. A feed entry and what a plugin reads get no form
and never the marker (`withoutDataRequest`,
`TestTheRequestMarkerNeverLeavesThePage`).

**The request page** ("Request about my data", `/meine-daten` in German,
`/my-data` in English) that the Legal pages card creates carries the marker
already, alone on its line, between the deadlines of the website's frameworks
and how the answer comes ([multilingual](multilingual.md#legal-pages-in-several-languages)).
Any other page may carry it too.

**In the preview** the editor's pane and the themed preview show a dashed box
where the form goes, in the operator's language, and neither the marker nor a
form (`expandDataRequestPreview`).
