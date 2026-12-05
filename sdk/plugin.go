// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Package plugin is what a Holzcloud plugin is written against.
//
// A plugin is an ordinary Go program compiled to WebAssembly. It registers the
// hooks it wants and then does nothing until the host calls it:
//
//	package main
//
//	import plugin "github.com/holzcloud/holzcloud-cms/sdk"
//
//	func init() {
//		plugin.OnContent(func(in plugin.ContentIn) (plugin.ContentOut, error) {
//			html := strings.ReplaceAll(in.HTML, "[[jahr]]", "2026")
//			return plugin.ContentOut{HTML: html, Changed: html != in.HTML}, nil
//		})
//	}
//
//	func main() {}
//
// Registration goes in init and not in main, and the empty main is not a
// mistake. A plugin is a WASI reactor: the host starts it with _initialize,
// which runs package initialisation and returns, and main never runs at all. A
// plugin that registered in main would compile, install, load, and then do
// nothing on every hook with no error anywhere — so this package says so out
// loud the first time a hook finds no handler. Registering in init is the same
// shape a database driver uses, so it is not as odd as it first looks.
//
// Build it with:
//
//	go run ./tools/wasm <name>
//
// and not by hand. The bare command reads well and produces bytes that the
// repository's own check rejects:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
//
// It is missing -buildvcs=false, which writes the git state of the moment into
// the module so that a second build at a later commit differs although no line
// of source did; -trimpath and -ldflags="-s -w", which the shipped modules
// carry; and a pinned GOTOOLCHAIN, without which the compiler that happens to
// be installed decides the output. `go run ./tools/wasm` supplies all four,
// packs the archive with a fixed timestamp so two runs are byte-identical, and
// `-check` is what CI runs to say whether a committed module still matches the
// source beside it.
//
// The two functions the host needs — the allocator and the entry point — are
// exported by this package. An author never writes an unsafe pointer, and the
// one place in the whole arrangement that does is here, written once and
// tested, rather than copied into every plugin with a different bug in it.
//
// Everything a plugin may reach goes through this package, and everything it
// reaches has to be declared in plugin.json first. A call to Set without
// "store" in the permissions returns ErrDenied, not a silent no-op: a plugin
// that appears to save and does not is worse than one that stops.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ABIVersion is the calling convention this SDK speaks. It has to match the
// "abi" field in plugin.json and the host that will run the module.
const ABIVersion = 1

// ErrDenied is returned when the manifest did not ask for the permission an
// operation needs.
var ErrDenied = errors.New("the plugin does not have this permission")

// --- what a hook receives and returns ---------------------------------------

// ContentIn is a page about to be sent to a visitor.
type ContentIn struct {
	WebsiteID int64  `json:"website_id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	HTML      string `json:"html"`
	// Query is the current request's query string, so a filter can react to
	// what came back in the address — the outcome of a form submission, say.
	Query string `json:"query,omitempty"`
	// Lang is the language this page is being served in — not the website's
	// first language, which is what Site().Locale gives: a page in a second
	// language is served in that one.
	Lang string `json:"lang,omitempty"`
	// Path is the address this page is being served under, so a filter can
	// point back at it. Not the same as Slug: the start page has the slug
	// "home" and is served at "/", and a page in a second language carries the
	// language in front of it.
	Path string `json:"path,omitempty"`
}

// ContentOut is the page after the plugin looked at it.
//
// Changed false leaves the page exactly as it was, which is the answer a plugin
// should give whenever it has nothing to do — it costs one round trip instead
// of a copy of every page.
type ContentOut struct {
	HTML    string `json:"html,omitempty"`
	Changed bool   `json:"changed"`
}

// RequestIn is a public request, for the request and route hooks.
type RequestIn struct {
	WebsiteID int64             `json:"website_id"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Query     string            `json:"query,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	// Body is the submission. A multipart form arrives here as an ordinary
	// encoded one: the host takes the files out and leaves the fields, so a
	// plugin written before attachments existed reads what it always read.
	Body string `json:"body,omitempty"`
	// Files are the attachments the host is holding for this request.
	//
	// Without the bytes, and there is no way to ask for them. A module that
	// could pull a five-megabyte file into its linear memory would be a way to
	// exhaust a small node with one request. What is here is the name, the kind
	// and the size — enough to decide, which is all a plugin has to do.
	//
	// Nothing is on the disk yet. Call KeepFiles after deciding the submission
	// is real; refuse it and simply do not call, and the files go away with the
	// request.
	Files []AttachedFile `json:"files,omitempty"`
	// Lang is the language this request is answered in, the same question
	// ContentIn.Lang answers for a page.
	Lang string `json:"lang,omitempty"`
}

// AttachedFile is one file that came in with a request.
type AttachedFile struct {
	// Field is the form field it arrived in.
	Field string `json:"field"`
	// Name is what the sender's computer called it.
	Name string `json:"name"`
	// MimeType is what the bytes say, never what the browser claimed.
	MimeType string `json:"mime_type"`
	// Size is the bytes actually read.
	Size int64 `json:"size"`
	// Refused says the host would not take this one, and why. Such a file is
	// not held and will not be kept; the reason is here so the sender can be
	// told.
	Refused string `json:"refused,omitempty"`
}

// RequestOut answers a request, or declines to.
type RequestOut struct {
	// Handled false means the host carries on as if the plugin had not run.
	Handled     bool              `json:"handled"`
	Status      int               `json:"status,omitempty"`
	Location    string            `json:"location,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
}

// AdminIn is a visit to the plugin's own admin screen. The host has already
// checked the operator's role and the CSRF token.
type AdminIn struct {
	WebsiteID int64               `json:"website_id,omitempty"`
	Method    string              `json:"method"`
	Path      string              `json:"path"`
	Form      map[string][]string `json:"form,omitempty"`
	// Query is the address's query string, so a plugin screen can have more
	// than one view and link between them.
	Query string `json:"query,omitempty"`
	// ReadOnly says the person on the screen may not publish, so nothing they
	// do here may change what visitors see at once. It is only set for a plugin
	// whose manifest declares "respects_read_only": true in its admin entry —
	// that declaration is the promise to read it. Refuse every write that
	// changes the public site (answer with a sentence through T) and draw no
	// control for it; private work, such as ticking off an order, stays open.
	// A plugin without it never sees it: the host refuses such a person's POST
	// before the call and runs their GET read-only (Set and Delete then fail).
	ReadOnly bool `json:"read_only,omitempty"`
}

// AdminOut is the screen. The HTML is sanitised by the host before it is
// placed, so a plugin cannot put a script into the admin.
type AdminOut struct {
	Title      string `json:"title,omitempty"`
	HTML       string `json:"html"`
	Redirect   string `json:"redirect,omitempty"`
	Flash      string `json:"flash,omitempty"`
	FlashError bool   `json:"flash_error,omitempty"`
	// Download hands the operator a file instead of drawing the screen. Nil
	// for every ordinary answer.
	Download *Download `json:"download,omitempty"`
}

// Download is a file a screen hands over instead of drawing itself — a list
// exported as CSV, most likely.
//
// It is deliberately narrow. The host forces the response to be an attachment
// with a content type from its own short list, because a plugin that could
// serve text/html from the administration's own address could put a page there
// that looks like the administration and is not.
type Download struct {
	// Filename is what the browser saves it as. The host strips anything that
	// is not a plain name.
	Filename string `json:"filename"`
	// ContentType has to be one the host allows; anything else becomes
	// application/octet-stream.
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body"`
}

// EventIn is something that happened. A plugin cannot change the outcome,
// which is what makes it safe to be told after the fact.
type EventIn struct {
	Name      string            `json:"name"`
	WebsiteID int64             `json:"website_id,omitempty"`
	Data      map[string]string `json:"data,omitempty"`
}

// Event names the host emits.
const (
	EventPageSaved    = "page.saved"
	EventPageDeleted  = "page.deleted"
	EventNotFound     = "request.notfound"
	EventMediaAdded   = "media.added"
	EventFormReceived = "form.received"
)

// The privacy hook's operations (see OnPrivacy).
const (
	// PrivacyFind asks which records belong to an address. Answer with
	// Records; the host refuses every write during it.
	PrivacyFind = "find"
	// PrivacyErase asks to remove the records under Keys, or to reduce one
	// the law says to keep (store RetainUntil with it and answer Kept).
	PrivacyErase = "erase"
	// PrivacyCorrect asks to set Field of the record Key to Value.
	PrivacyCorrect = "correct"
	// PrivacyExpire asks to delete the records of Kind that came in before
	// Before, at most Limit, answering More when there are more.
	PrivacyExpire = "expire"
)

// The kinds a privacy record belongs to — the retention kinds the operator
// sets a period for.
const (
	PrivacyKindFormSubmission = "form_submission"
	PrivacyKindOrder          = "order"
)

// PrivacyIn is the host's privacy question. Times are RFC 3339 in UTC.
type PrivacyIn struct {
	Op string `json:"op"`
	// Email is find's address, trimmed. Compare it in any letter case.
	// correct may receive it as the address being replaced.
	Email string `json:"email,omitempty"`
	// Keys are erase's records: keys your own find returned. Refuse the
	// whole call if one is not among your records, before deleting anything.
	Keys []string `json:"keys,omitempty"`
	// Key, Field and Value are correct's.
	Key   string `json:"key,omitempty"`
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`
	// Kind and Before are expire's.
	Kind   string `json:"kind,omitempty"`
	Before string `json:"before,omitempty"`
	// RetainUntil is the date until which a record erase reduces has to be
	// kept. Store it with the record.
	RetainUntil string `json:"retain_until,omitempty"`
	// Limit bounds expire. A call has two seconds, like every hook.
	Limit int `json:"limit,omitempty"`
}

// PrivacyField is one value of a record.
type PrivacyField struct {
	// Name is the stable key the export uses ("name", "email").
	Name string `json:"name"`
	// Label is what the operator reads: pass it through T.
	Label string `json:"label"`
	Value string `json:"value"`
}

// PrivacyRecord is one record that belongs to the person.
type PrivacyRecord struct {
	// Key is your storage key.
	Key string `json:"key"`
	// Kind is one of the PrivacyKind constants.
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Time is when the record came in.
	Time   string         `json:"time"`
	Fields []PrivacyField `json:"fields,omitempty"`
	// Correctable names the fields your correct accepts.
	Correctable []string `json:"correctable,omitempty"`
	// MediaIDs are the record's files, such as the attachments KeepFiles
	// returned. The host deletes only a file KeepFiles stored for your plugin
	// on this website; any other id is refused and reported.
	MediaIDs []int64 `json:"media_ids,omitempty"`
	// Erased marks a record already reduced to what has to be kept.
	Erased bool `json:"erased,omitempty"`
	// RetainUntil is, for an erased record, the date you stored at its
	// erasure (RFC 3339): the host tells the person it is kept until then.
	RetainUntil string `json:"retain_until,omitempty"`
}

// PrivacyKept is a record erase reduced instead of deleting.
type PrivacyKept struct {
	Key string `json:"key"`
	// Fields are the stable names of what stayed.
	Fields []string `json:"fields"`
	// Until is the date stored with the record.
	Until string `json:"until"`
}

// PrivacyOut is the answer. Each operation fills its own part.
type PrivacyOut struct {
	Records  []PrivacyRecord `json:"records,omitempty"`
	Deleted  int             `json:"deleted,omitempty"`
	Kept     []PrivacyKept   `json:"kept,omitempty"`
	MediaIDs []int64         `json:"media_ids,omitempty"`
	More     bool            `json:"more,omitempty"`
	// Error is filled in by the SDK from the error your handler returns, so
	// that the host can tell a refusal from "nothing found". Return an error
	// rather than setting it. Return what you already did with it — Deleted,
	// Kept and MediaIDs of the records erase or expire handled before the
	// failure — and the host still processes those; Records of a failed
	// call are dropped.
	Error string `json:"error,omitempty"`
}

// Page is a published page as a plugin sees it.
//
// Published only, always. There is no way to ask for a draft: an unfinished
// page is not public, and the host holds that line rather than trusting each
// plugin to.
type Page struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	// Excerpt is the short plain-text summary. HTML is the full body and is
	// filled only by GetPage — a list of a hundred pages with their bodies
	// would be the whole site in one payload.
	Excerpt string `json:"excerpt,omitempty"`
	HTML    string `json:"html,omitempty"`
	// Snippet is the matching passage with <mark> around the terms, from
	// SearchPages.
	Snippet string `json:"snippet,omitempty"`
	// PublishedAt is RFC 3339 in UTC, or empty.
	PublishedAt string `json:"published_at,omitempty"`
	IsPost      bool   `json:"is_post,omitempty"`

	// Felder and Gruppen are the website's own fields, filled only by the
	// calls that ask for them. As stored: a picture is its media id, a number
	// is the text somebody typed — with a comma, if that is what they typed.
	Fields map[string]string              `json:"fields,omitempty"`
	Groups map[string][]map[string]string `json:"groups,omitempty"`
}

// Feld returns one of the website's own fields, or the empty string.
func (p Page) Field(key string) string { return p.Fields[key] }

// RenderArg asks the host to draw a public page in the website's theme.
//
// This is what makes a plugin's page look like part of the site: the header,
// the menus, the stylesheet and the footer are the theme's, and the plugin
// supplies only what goes in the middle. Needs "render".
type RenderArg struct {
	Title string `json:"title"`
	Slug  string `json:"slug,omitempty"`
	// HTML is the body. The host sanitises it with the same policy as page
	// content, so anything that executes is removed on the way through.
	HTML        string `json:"html,omitempty"`
	Description string `json:"description,omitempty"`
	// NoIndex keeps the page out of search engines, which is what a result
	// list or a form response wants.
	NoIndex bool `json:"no_index,omitempty"`

	// View selects a theme view: empty or ViewPage for an ordinary page,
	// ViewSearch for the result list every theme already styles.
	View string `json:"view,omitempty"`
	// Search fills the search view and is ignored for any other.
	Search *RenderSearch `json:"search,omitempty"`
}

// Views a plugin may ask for.
const (
	ViewPage   = "page.html"
	ViewSearch = "search.html"
)

// RenderSearch is a result list in the theme's own styling.
type RenderSearch struct {
	Query string `json:"query,omitempty"`
	// Submitted separates "nothing typed yet" from "nothing found", which need
	// different words on the page.
	Submitted bool        `json:"submitted,omitempty"`
	Results   []RenderHit `json:"results,omitempty"`
}

// RenderHit is one entry in a result list.
type RenderHit struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	// Snippet may contain <mark> and nothing else: the host escapes it and
	// puts back only that one element.
	Snippet string `json:"snippet,omitempty"`
}

// Settings are the parts of a website a plugin may see.
type Settings struct {
	WebsiteID   int64  `json:"website_id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Locale      string `json:"locale"`
	TimeZone    string `json:"timezone"`
	URL         string `json:"url,omitempty"`
	BlogBase    string `json:"blog_base,omitempty"`
	// ContactEmail is the address the operator publishes.
	ContactEmail string `json:"contact_email,omitempty"`
	// Locales are the languages this website publishes in, Locale first. A
	// plugin that keeps a sentence of the operator's own needs to know how many
	// times to ask for it: one sentence on a website published in two languages
	// is a sentence half the visitors cannot read.
	Locales []Locale `json:"locales,omitempty"`
}

// Locale is one language a website publishes in: the tag, and the name in that
// language itself, which is the one an operator recognises at a glance.
type Locale struct {
	Tag  string `json:"tag"`
	Name string `json:"name,omitempty"`
}

// --- registering hooks ------------------------------------------------------

var (
	onContent  func(ContentIn) (ContentOut, error)
	onRequest  func(RequestIn) (RequestOut, error)
	onRoute    func(RequestIn) (RequestOut, error)
	onNotFound func(RequestIn) (RequestOut, error)
	onAdmin    func(AdminIn) (AdminOut, error)
	onEvent    func(EventIn) error
	onPrivacy  func(PrivacyIn) (PrivacyOut, error)
)

// OnContent filters a page's HTML before it is sent.
func OnContent(f func(ContentIn) (ContentOut, error)) { onContent = f }

// OnRequest runs before a public request is routed and may answer it outright.
func OnRequest(f func(RequestIn) (RequestOut, error)) { onRequest = f }

// OnRoute answers one of the paths declared in plugin.json.
func OnRoute(f func(RequestIn) (RequestOut, error)) { onRoute = f }

// OnNotFound runs only when the core found nothing, just before the 404 page.
//
// Prefer it over OnRequest whenever the plugin only cares about addresses that
// do not exist: a request hook is called on every page view, this one only on a
// miss. It is what a redirect table wants.
func OnNotFound(f func(RequestIn) (RequestOut, error)) { onNotFound = f }

// OnAdmin renders the plugin's screen in the admin.
func OnAdmin(f func(AdminIn) (AdminOut, error)) { onAdmin = f }

// OnEvent is told that something happened.
func OnEvent(f func(EventIn) error) { onEvent = f }

// OnPrivacy answers the operator's questions about one person's data: find,
// erase, correct and expire (PrivacyIn.Op). A plugin that stores what a
// visitor typed — a message, an order — should answer it; one that keeps data
// and does not is named on the Privacy screen as not searched. Declare
// "privacy" in plugin.json's hooks as well.
func OnPrivacy(f func(PrivacyIn) (PrivacyOut, error)) { onPrivacy = f }

// dispatch routes one call from the host to the registered handler.
//
// A hook nobody registered returns nothing rather than an error: the manifest
// may declare a hook the plugin only handles in a later version, and a hard
// failure there would be a plugin that looks broken while working as intended.
func dispatch(hook string, payload []byte) ([]byte, error) {
	warnIfEmpty()
	switch hook {
	case "content":
		return call(payload, onContent)
	case "request":
		return call(payload, onRequest)
	case "route":
		return call(payload, onRoute)
	case "notfound":
		return call(payload, onNotFound)
	case "admin":
		return call(payload, onAdmin)
	case "privacy":
		return privacyCall(payload)
	case "event":
		if onEvent == nil {
			return nil, nil
		}
		var in EventIn
		if err := json.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		return nil, onEvent(in)
	}
	return nil, fmt.Errorf("unbekannter Haken %q", hook)
}

// warnIfEmpty says something once when a hook arrives and nothing is
// registered.
//
// This is the mistake every plugin author makes exactly once: registering in
// main, which a reactor module never runs. Without this the plugin is silent
// and correct-looking, and the only symptom is a feature that does not happen.
var warned bool

func warnIfEmpty() {
	if warned || onContent != nil || onRequest != nil || onRoute != nil ||
		onNotFound != nil || onAdmin != nil || onEvent != nil || onPrivacy != nil {
		return
	}
	warned = true
	Log("error", "no hook registered — registration belongs in func init(), "+
		"not in func main(): a reactor module never runs main")
}

// privacyCall is call for the privacy hook, with one difference: an error
// travels back inside the answer instead of becoming a log line and an empty
// answer. For every other hook an empty answer means "nothing to do"; for
// this one it would mean "nothing found", and a privacy answer that silently
// lost a plugin's records looks complete.
func privacyCall(payload []byte) ([]byte, error) {
	if onPrivacy == nil {
		return nil, nil
	}
	var in PrivacyIn
	if err := json.Unmarshal(payload, &in); err != nil {
		return json.Marshal(PrivacyOut{Error: err.Error()})
	}
	out, err := onPrivacy(in)
	if err != nil {
		// What the handler did before it failed goes back with the error:
		// records deleted are gone, and the host still has to delete their
		// files and count them. Records found do not: half an answer to
		// "what do you hold" would read as the whole of it.
		out.Records = nil
		out.Error = err.Error()
		return json.Marshal(out)
	}
	return json.Marshal(out)
}

// call unmarshals, runs a handler and marshals the answer.
func call[In, Out any](payload []byte, f func(In) (Out, error)) ([]byte, error) {
	if f == nil {
		return nil, nil
	}
	var in In
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, err
	}
	out, err := f(in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// --- what a plugin may ask the host for -------------------------------------

// Log writes a line to the server's log. Needs the "log" permission.
//
// The plugin's name is added by the host, so a line can never look like it came
// from somewhere else.
func Log(level, message string) {
	_, _ = hostJSON("log", map[string]string{"level": level, "message": message})
}

// Logf is Log with a format string.
func Logf(level, format string, args ...any) { Log(level, fmt.Sprintf(format, args...)) }

// # The three sentences T cannot reach
//
// A plugin's name, its description and the label of its admin screen are not
// written by the module. They stand in plugin.json, and the host reads them
// before the module exists: the sidebar is drawn whether or not the plugin has
// ever been called, and the plugin list has to describe a plugin that is
// switched off.
//
// So they carry their own translations, in the manifest, under "lang":
//
//	{
//	  "name": "Guestbook",
//	  "description": "Takes entries and shows them.",
//	  "admin": { "label": "Entries" },
//	  "lang": {
//	    "fr": {
//	      "Guestbook": "Livre d'or",
//	      "Takes entries and shows them.": "Reçoit les entrées et les affiche.",
//	      "Entries": "Entrées"
//	    }
//	  }
//	}
//
// Same rule as everywhere else in this program and in a theme's own
// lang/<tag>.json: the English sentence is the key, there are no invented
// identifiers, and a key the catalogue does not have falls back to the sentence.
// A regional tag asks its base language first, so a Swiss German operator finds
// the plain German catalogue without the plugin declaring one twice. Leave
// "lang" out entirely and the manifest is exactly the manifest this host
// accepted before v2.3 — nothing is required, and nothing is lost except the
// translation.
//
// It is the OPERATOR's language, never the visitor's. These three strings only
// ever appear in the administration, so unlike T below they have only one
// question to answer.
//
// T is one sentence in the language the operator is reading right now.
//
// Write the sentence in English, as the host's own screens do; `go run
// ./tools/i18n` collects every literal handed to this function and reports it
// as open until de, es, fr and it have it. A sentence the catalogue does not
// know comes back unchanged, so a plugin that ships before its translations
// still reads correctly — in English.
//
// It needs no permission. Asking for a word is not asking for anybody's data,
// and a plugin that could not reach the catalogue would have to ship one
// language and print it to everyone.
//
// A failure is silent on purpose: a screen that cannot draw because a word
// could not be looked up is worse than a screen in the source language.
func T(s string) string {
	raw, err := hostJSON("translate", map[string]string{"text": s})
	if err != nil {
		return s
	}
	var r struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Text == "" {
		return s
	}
	return r.Text
}

// N marks a sentence for the catalogue without translating it here.
//
// For the sentences a plugin builds before it knows the reader — a table of
// refusals filled in at start-up, a list of field kinds — where T would ask the
// host at a moment when there is no request and therefore no language. The
// value comes back unchanged; what it does is be visible to `tools/i18n`, which
// reads the argument of every N, T and Tf in plugins/ and puts it in the
// catalogue. Wrap the sentence in T where it is rendered.
//
// The twin of i18n.N on the host's side, and the same one-line body for the
// same reason.
func N(s string) string { return s }

// Tf is T with a format string. The FRAME is translated and then filled in, so
// a language that wants the parts the other way round can say so.
func Tf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// KeepFiles stores the attachments that came in with this request. Needs
// "attach".
//
// Nothing is on the disk until this is called, which is what lets a form run
// its spam traps first: refuse the submission and simply do not call this, and
// the files go away with the request. Call it after deciding and not before.
//
// The bytes are never yours. What comes back is a media id per file, which is
// what goes into a page, into a link, or into whatever you store — and reading
// the file back is not something a plugin can do.
//
// An empty answer with a nil error means there was nothing to keep: no file
// came in, or the host is not holding any. That is ordinary, not a failure.
func KeepFiles() ([]KeptFile, error) {
	raw, err := hostJSON("files.keep", struct{}{})
	if err != nil {
		return nil, err
	}
	var r struct {
		Kept []KeptFile `json:"kept"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return r.Kept, nil
}

// KeptFile is one attachment now stored.
type KeptFile struct {
	// Field is the form field it arrived in, so a form with two file fields can
	// tell them apart.
	Field string `json:"field"`
	// MediaID is the record in this website's media, and the only handle there
	// is.
	MediaID int64 `json:"media_id"`
	// Name is what the sender's computer called it.
	Name string `json:"name"`
	// Filename is the name it has HERE, which is the handle /media/ takes.
	Filename string `json:"filename"`
	// Existed marks a file that was already stored byte for byte. The id is the
	// existing one; nothing was written twice.
	Existed bool `json:"existed,omitempty"`
}

// Get reads one value from the plugin's own space for the current website.
// Needs "store". A missing key is not an error.
func Get(key string) (string, bool, error) { return get(key, false) }

// GlobalGet reads from the plugin's installation-wide space, for settings that
// are not about a particular site.
func GlobalGet(key string) (string, bool, error) { return get(key, true) }

func get(key string, global bool) (string, bool, error) {
	raw, err := hostJSON("store.get", storeArg{Key: key, Global: global})
	if err != nil {
		return "", false, err
	}
	var r struct {
		Value string `json:"value"`
		Found bool   `json:"found"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", false, err
	}
	return r.Value, r.Found, nil
}

// Set writes one value. Needs "store".
func Set(key, value string) error {
	_, err := hostJSON("store.set", storeArg{Key: key, Value: value})
	return err
}

// GlobalSet writes to the installation-wide space.
func GlobalSet(key, value string) error {
	_, err := hostJSON("store.set", storeArg{Key: key, Value: value, Global: true})
	return err
}

// Delete removes one value.
func Delete(key string) error {
	_, err := hostJSON("store.delete", storeArg{Key: key})
	return err
}

// List returns the keys under a prefix with their values, at most limit of
// them. The host caps the limit at a thousand: a plugin should not pull its
// whole storage through the boundary in one call.
func List(prefix string, limit int) (map[string]string, error) {
	raw, err := hostJSON("store.list", storeArg{Prefix: prefix, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if len(raw) == 0 {
		return out, nil
	}
	return out, json.Unmarshal(raw, &out)
}

// Site returns the current website's settings. Needs "settings".
func Site() (Settings, error) {
	raw, err := hostJSON("settings", struct{}{})
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	return s, json.Unmarshal(raw, &s)
}

// Pages lists published pages, newest first, at most limit of them. Needs
// "pages:read". The host caps the limit at a hundred.
func Pages(limit, offset int) ([]Page, int, error) {
	return pages("pages.list", pagesArg{Limit: limit, Offset: offset})
}

// PagesWithFields is Pages with the website's own fields attached.
//
// A separate call rather than an option on Pages: the fields are a second
// payload per page, and a plugin that does not need them should not pay for
// them on every call.
func PagesWithFields(limit, offset int) ([]Page, int, error) {
	return pages("pages.list", pagesArg{Limit: limit, Offset: offset, WithFields: true})
}

// Posts is Pages narrowed to archive entries.
func Posts(limit, offset int) ([]Page, int, error) {
	return pages("pages.list", pagesArg{Limit: limit, Offset: offset, PostsOnly: true})
}

// GetPage returns one published page with its body, or ok false if there is no
// such page — which is also the answer for a draft.
func GetPage(slug string) (Page, bool, error) {
	list, _, err := pages("pages.get", pagesArg{Slug: slug})
	if err != nil || len(list) == 0 {
		return Page{}, false, err
	}
	return list[0], true, nil
}

// SearchPages runs the site search over published pages. Each result carries a
// Snippet with <mark> around the matching terms.
func SearchPages(query string, limit int) ([]Page, error) {
	list, _, err := pages("pages.search", pagesArg{Query: query, Limit: limit})
	return list, err
}

func pages(op string, arg pagesArg) ([]Page, int, error) {
	raw, err := hostJSON(op, arg)
	if err != nil {
		return nil, 0, err
	}
	var r struct {
		Pages []Page `json:"pages"`
		Total int    `json:"total"`
	}
	if len(raw) == 0 {
		return nil, 0, nil
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, 0, err
	}
	return r.Pages, r.Total, nil
}

// Render draws a page in the website's theme and returns the finished HTML,
// ready to be put in RequestOut.Body. Needs "render".
//
// It only works while a public request is being answered: there is no site to
// draw from an admin screen, and asking there is an error rather than a page.
func Render(a RenderArg) (string, error) {
	raw, err := hostJSON("render", a)
	if err != nil {
		return "", err
	}
	var r struct {
		HTML string `json:"html"`
	}
	return r.HTML, json.Unmarshal(raw, &r)
}

// Notify sends one message to the operator of the current website. Needs
// "notify".
//
// The recipient is not the plugin's to choose: it goes to the notification
// address in the website's settings and nowhere else. A plugin that could name
// an address would be a mail relay with a public web interface.
//
// queued false with a nil error means there was nowhere to send it — no mail
// server, or no address on this website. That is an ordinary state and not a
// failure; reason says which.
func Notify(subject, body, replyTo string) (queued bool, reason string, err error) {
	queued, _, reason, err = send(notifyArg{Subject: subject, Body: body, ReplyTo: replyTo})
	return queued, reason, err
}

// NotifyAndConfirm is Notify plus one copy to replyTo, so the person who wrote
// knows it arrived. Needs "notify" AND "confirm".
//
// The copy goes to replyTo and to no other address — that bound is what keeps
// this from being a mail relay, and it is enforced by the host and not here.
// The operator also has to switch receipts on for the website; until they do,
// confirmed comes back false with no error, and that is an ordinary state. The
// message arrived either way, so a plugin must not turn it into something a
// visitor reads.
func NotifyAndConfirm(subject, body, replyTo, confirmSubject, confirmBody string) (queued, confirmed bool, reason string, err error) {
	return send(notifyArg{
		Subject: subject, Body: body, ReplyTo: replyTo,
		Confirm: true, ConfirmSubject: confirmSubject, ConfirmBody: confirmBody,
	})
}

func send(a notifyArg) (queued, confirmed bool, reason string, err error) {
	raw, err := hostJSON("notify", a)
	if err != nil {
		return false, false, "", err
	}
	var r struct {
		Queued    bool   `json:"queued"`
		Confirmed bool   `json:"confirmed"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return false, false, "", err
	}
	return r.Queued, r.Confirmed, r.Reason, nil
}

type notifyArg struct {
	Subject        string `json:"subject"`
	Body           string `json:"body"`
	ReplyTo        string `json:"reply_to,omitempty"`
	Confirm        bool   `json:"confirm,omitempty"`
	ConfirmSubject string `json:"confirm_subject,omitempty"`
	ConfirmBody    string `json:"confirm_body,omitempty"`
}

type pagesArg struct {
	Slug       string `json:"slug,omitempty"`
	Query      string `json:"query,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	PostsOnly  bool   `json:"posts_only,omitempty"`
	WithFields bool   `json:"with_fields,omitempty"`
}

type storeArg struct {
	Key    string `json:"key,omitempty"`
	Value  string `json:"value,omitempty"`
	Prefix string `json:"prefix,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Global bool   `json:"global,omitempty"`
}

// hostJSON marshals an argument, calls the host and returns the raw answer.
func hostJSON(op string, arg any) ([]byte, error) {
	a, err := json.Marshal(arg)
	if err != nil {
		return nil, err
	}
	return hostCall(op, a)
}
