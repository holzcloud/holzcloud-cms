// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

// The calling convention between the host and a plugin.
//
// Two rules shape all of it. Everything crosses the boundary as bytes in the
// guest's own linear memory, because that is the only thing WebAssembly can
// pass; and the host never allocates inside the guest, because doing so means
// calling back into a module that is in the middle of calling out, and that
// re-entrancy is where this kind of bridge grows its hardest bugs.
//
// So: the guest hands the host a buffer it already owns, and the host either
// fills it or says how much room it would have needed. Two calls in the worst
// case, none of them re-entrant, and a guest that never has to trust a pointer
// it did not make.
//
// Payloads are JSON. Not because it is fast — it is not — but because a plugin
// author debugging why a hook does nothing can print the bytes and read them.
// The calls that matter run once per request, not once per row.

// HostModule is the import namespace the guest links against.
const HostModule = "holzcloud"

// Functions the host exports to the guest.
const (
	// FnCall is the only way into the host: an operation name, an argument,
	// and a buffer to write the answer into. One function rather than thirty
	// keeps the import section of every plugin identical, so the host can add
	// an operation without any existing module needing a rebuild.
	FnCall = "hc_call"
)

// Functions the guest must export.
const (
	// GuestAlloc reserves n bytes in guest memory and returns the offset. The
	// host uses it to hand over the input of a hook. The guest owns what it
	// returns and is free to reuse or drop it after the call.
	GuestAlloc = "hc_alloc"
	// GuestHandle is the single entry point. It receives the hook name and the
	// payload, and returns offset and length of its answer, packed.
	GuestHandle = "hc_handle"
)

// Status codes in the high half of a hc_call result.
const (
	// StatusOK means the low half is the number of bytes written.
	StatusOK = 0
	// StatusError means the low half is the length of an error message that
	// was written into the buffer.
	StatusError = 1
	// StatusShort means nothing was written and the low half is how many bytes
	// the answer needs. The guest allocates that much and calls again.
	StatusShort = 2
	// StatusDenied means the plugin did not declare the permission this
	// operation needs. It is deliberately distinct from a plain error: it is a
	// mistake in the manifest, not in the code, and the message says so.
	StatusDenied = 3
)

// pack puts a status and a length into the single i64 a wasm function returns.
func pack(status, n uint32) uint64 { return uint64(status)<<32 | uint64(n) }

// unpack splits what the guest returned from hc_handle: an offset and a length.
func unpack(v uint64) (ptr, n uint32) { return uint32(v >> 32), uint32(v) }

// Operations a guest may ask the host for.
//
// The name carries the permission it needs, so a reader of a manifest can tell
// what a plugin will be able to do without reading its code.
const (
	OpLog         = "log"
	OpStoreGet    = "store.get"
	OpStoreSet    = "store.set"
	OpStoreDelete = "store.delete"
	OpStoreList   = "store.list"
	OpSettings    = "settings"
	OpPagesList   = "pages.list"
	OpPagesGet    = "pages.get"
	OpPagesSearch = "pages.search"
	OpRender      = "render"
	OpNotify      = "notify"
	OpTranslate   = "translate"
	OpKeepFiles   = "files.keep"
)

// opPermission maps an operation to the permission that unlocks it.
var opPermission = map[string]string{
	OpLog:         PermLog,
	OpStoreGet:    PermStore,
	OpStoreSet:    PermStore,
	OpStoreDelete: PermStore,
	OpStoreList:   PermStore,
	OpSettings:    PermSettings,
	OpPagesList:   PermPagesRead,
	OpPagesGet:    PermPagesRead,
	OpPagesSearch: PermPagesRead,
	OpRender:      PermRender,
	OpNotify:      PermNotify,
	// Translating needs no permission, and the empty string is how that is
	// said. A plugin that asks for a word in the operator's language is asking
	// for nothing of theirs: the catalogue is the host's, the answer carries no
	// data of any website, and a plugin that could not reach it would have to
	// ship German, which is exactly what a host catalogue exists to prevent.
	OpTranslate: PermNone,
	OpKeepFiles: PermAttach,
}

// KeepFilesResult is what the host stored.
type KeepFilesResult struct {
	Kept []KeptFile `json:"kept,omitempty"`
}

// KeptFile is one attachment now on the disk.
type KeptFile struct {
	// Field is the form field it arrived in, so a plugin with two file fields
	// can tell them apart.
	Field string `json:"field"`
	// MediaID is the record in this website's media. It is the only handle a
	// plugin gets: reading the bytes back is not a thing it can do.
	MediaID int64 `json:"media_id"`
	// Name is what the sender's computer called it, for showing in a list.
	Name string `json:"name"`
	// Filename is the name it has HERE, which is the handle /media/ takes. A
	// fresh one, so two senders cannot collide and nobody can choose a path.
	Filename string `json:"filename"`
	// Existed marks a file that was already stored, byte for byte. The id is
	// the existing one and nothing was written twice.
	Existed bool `json:"existed,omitempty"`
}

// PermNone marks an operation every plugin may call.
const PermNone = ""

// TranslateArg is what OpTranslate takes: the source sentence, verbatim.
type TranslateArg struct {
	Text string `json:"text"`
}

// TranslateResult is the sentence in the operator's language, or the source
// sentence again when the catalogue does not have it.
type TranslateResult struct {
	Text string `json:"text"`
}

// --- payloads ---------------------------------------------------------------

// LogArg is what OpLog takes.
type LogArg struct {
	// Level is "debug", "info", "warn" or "error". Anything else is logged at
	// info: a plugin should not be able to make a line disappear by inventing
	// a level, nor to raise one to error.
	Level   string `json:"level"`
	Message string `json:"message"`
}

// StoreArg is what the store operations take.
type StoreArg struct {
	Key string `json:"key"`
	// Value is only read by store.set.
	Value string `json:"value,omitempty"`
	// Prefix and Limit are only read by store.list.
	Prefix string `json:"prefix,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	// Global asks for the plugin's installation-wide space instead of the
	// current website's. A plugin that keeps a setting rather than content
	// says so here.
	Global bool `json:"global,omitempty"`
}

// StoreResult is what store.get returns.
type StoreResult struct {
	Value string `json:"value"`
	Found bool   `json:"found"`
}

// SettingsResult is what OpSettings returns: the parts of a website a plugin
// may see. Deliberately not the whole record — a plugin has no business with
// the offline message or the design tokens.
type SettingsResult struct {
	WebsiteID   int64  `json:"website_id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Locale      string `json:"locale"`
	TimeZone    string `json:"timezone"`
	URL         string `json:"url,omitempty"`
	BlogBase    string `json:"blog_base,omitempty"`
	// ContactEmail is the address the operator publishes. It is on the site
	// already, so a plugin that draws a contact form may offer it too.
	ContactEmail string `json:"contact_email,omitempty"`
	// Locales are the languages this website publishes in, Locale first.
	//
	// A plugin that keeps a sentence of the operator's own — a consent text, a
	// thank-you — needs to know how many times to ask for it. Without this it
	// can only keep one, and one sentence on a website published in two
	// languages is a sentence half the visitors cannot read.
	Locales []Locale `json:"locales,omitempty"`
}

// Locale is one language a website publishes in.
//
// The tag and the name in that language itself, because an operator picking
// between boxes recognises "Français" and has to think about "fr" — the same
// reason the wording screen shows the native name.
type Locale struct {
	Tag  string `json:"tag"`
	Name string `json:"name,omitempty"`
}

// MaxPagesLimit bounds how many pages one call may return.
//
// A plugin asking for everything on a site with two thousand pages would build
// a payload of megabytes and copy it into a sandbox with sixteen. The limit is
// enforced by the host, not suggested to the plugin.
const MaxPagesLimit = 100

// PagesArg is what the page operations take.
type PagesArg struct {
	// Slug selects one page, for pages.get.
	Slug string `json:"slug,omitempty"`
	// Query is the search terms, for pages.search.
	Query string `json:"query,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Offset pages through pages.list.
	Offset int `json:"offset,omitempty"`
	// PostsOnly narrows pages.list to archive entries.
	PostsOnly bool `json:"posts_only,omitempty"`
	// WithFields asks for the website's own fields along with each page.
	//
	// Off by default and asked for explicitly: a shop needs the price, and a
	// search does not — sending them always would put a copy of every page's
	// extra data through a sandbox that has sixteen megabytes in total.
	WithFields bool `json:"with_fields,omitempty"`
}

// PageInfo is one page as a plugin sees it.
//
// Published pages only, in every operation and every hook, including the admin
// one. A plugin that could read drafts would be a way around the rule that an
// unfinished page is not public, and the place that rule has to hold is here —
// the host — not in the good intentions of whoever wrote the module.
type PageInfo struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	// Excerpt is the short plain-text summary; HTML is the full body and is
	// filled only by pages.get, because sending it for a list of a hundred
	// pages would be the whole site in one payload.
	Excerpt string `json:"excerpt,omitempty"`
	HTML    string `json:"html,omitempty"`
	// Snippet is the matching passage with <mark> around the terms, from
	// pages.search.
	Snippet     string `json:"snippet,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
	IsPost      bool   `json:"is_post,omitempty"`

	// Fields and Groups are the website's own fields, filled only when the
	// query asked for them. The values are as stored: a picture is its media
	// id, a number is the text that was typed.
	Fields map[string]string              `json:"fields,omitempty"`
	Groups map[string][]map[string]string `json:"groups,omitempty"`
}

// PagesResult is what the page operations return.
type PagesResult struct {
	Pages []PageInfo `json:"pages"`
	// Total is how many there are in all, so a plugin can page through.
	Total int `json:"total,omitempty"`
}

// RenderArg asks the host to draw a public page in the website's theme.
//
// This is what makes a public plugin look like part of the site rather than a
// bare page in the wrong font. The plugin supplies the content; the header, the
// menus, the stylesheet and the footer are the theme's, and the plugin never
// sees them.
type RenderArg struct {
	Title string `json:"title"`
	Slug  string `json:"slug,omitempty"`
	// HTML is the body. It is sanitised with the same policy as page content
	// before it reaches a template, so a plugin cannot put a script on the
	// public site any more than an editor can.
	HTML string `json:"html,omitempty"`
	// Description fills the meta description; NoIndex keeps the page out of
	// search engines, which is what a result list wants.
	Description string `json:"description,omitempty"`
	NoIndex     bool   `json:"no_index,omitempty"`

	// View selects a theme view. Empty means the ordinary page view. Only the
	// names below are accepted: a plugin naming a file would be a way to ask the
	// theme loader for something that is not a view at all.
	View string `json:"view,omitempty"`
	// Search fills the search view, which every theme already styles. Ignored
	// for any other view.
	Search *RenderSearch `json:"search,omitempty"`
}

// Views a plugin may ask for.
const (
	ViewPage   = "page.html"
	ViewSearch = "search.html"
)

// RenderSearch is the result list of the search view.
type RenderSearch struct {
	Query string `json:"query,omitempty"`
	// Submitted separates "nothing typed yet" from "nothing found", which need
	// different words on the page.
	Submitted bool        `json:"submitted,omitempty"`
	Results   []RenderHit `json:"results,omitempty"`
}

// RenderHit is one entry in a rendered result list.
type RenderHit struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	// Snippet may contain <mark>; it is escaped by the host except for that
	// one element, so a plugin cannot smuggle markup into a result row.
	Snippet string `json:"snippet,omitempty"`
}

// NotifyArg is one message to the operator.
//
// No recipient field, on purpose: the host decides where it goes, from the
// website's own settings. What a plugin controls is the subject, the text and
// where a reply should land.
type NotifyArg struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// ReplyTo lets the operator answer the person the message is about — the
	// visitor who sent an enquiry, say. It is checked by the host and dropped
	// if it is not an address.
	ReplyTo string `json:"reply_to,omitempty"`
	// Confirm asks for one copy to go to ReplyTo as well, so the person who
	// wrote knows it arrived.
	//
	// Deliberately not a second address: the copy goes where the reply would
	// go, and nowhere else. See PermConfirm for why that bound is the whole
	// design, and note that the host also needs the operator's own switch —
	// asking is not the same as being allowed.
	Confirm bool `json:"confirm,omitempty"`
	// ConfirmSubject and ConfirmBody are what the sender reads. They are
	// separate from Subject and Body because the two messages are for two
	// different people: the operator gets "New enquiry from Anna Beispiel" and
	// the sender gets their own words back with a sentence saying they arrived.
	// Empty means the operator's text is copied, which is a poor confirmation
	// and never what a plugin should send.
	ConfirmSubject string `json:"confirm_subject,omitempty"`
	ConfirmBody    string `json:"confirm_body,omitempty"`
}

// NotifyResult says what happened.
type NotifyResult struct {
	// Queued false with no error means there was nowhere to send it: no mail
	// server, or no notification address on this website. That is a normal
	// state and not a failure, and a plugin should not treat it as one.
	Queued bool   `json:"queued"`
	Reason string `json:"reason,omitempty"`
	// Confirmed says whether the copy to the sender went out. False with
	// Queued true is the ordinary state: the plugin asked, and the permission
	// or the operator's switch said no. A plugin must not turn that into an
	// error a visitor reads — their message arrived either way.
	Confirmed bool `json:"confirmed,omitempty"`
}

// MaxNotifyBytes bounds one notification.
const MaxNotifyBytes = 16 << 10

// RenderResult is the finished page.
type RenderResult struct {
	HTML string `json:"html"`
}

// --- hook payloads ----------------------------------------------------------

// ContentIn is what the content hook receives.
type ContentIn struct {
	WebsiteID int64  `json:"website_id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	HTML      string `json:"html"`
	// Query is the current request's query string.
	//
	// A filter that puts a form on a page needs it: the outcome of the last
	// submission comes back in the address, and without it the plugin would
	// have to draw the form and the answer to it in two different places.
	Query string `json:"query,omitempty"`
	// Lang is the language this page is being served in.
	//
	// Not SettingsResult.Locale, which is the website's first language: a page
	// in the website's second language is served in that second one, and a
	// plugin that drew the visitor's part of the page from the website's
	// language would answer half of them in the wrong one.
	Lang string `json:"lang,omitempty"`
	// Path is the address this page is being served under.
	//
	// Not derivable from Slug: the start page has the slug "home" and lives at
	// "/", and a page in a language that is not the website's first carries the
	// language in front of it. A plugin that has to point back at the page it
	// stands on — a form that submits to itself, a link that keeps the
	// visitor's place — would otherwise have to guess both rules and would get
	// the start page wrong every time.
	Path string `json:"path,omitempty"`
}

// ContentOut is what it may change.
//
// A hook that returns nothing at all leaves the page alone, which is what makes
// it safe to call a plugin on every page: the cost of a plugin that has nothing
// to say is one JSON round trip, not a mangled page.
type ContentOut struct {
	HTML    string `json:"html,omitempty"`
	Changed bool   `json:"changed"`
}

// RequestIn is what the request, route and notfound hooks receive.
type RequestIn struct {
	WebsiteID int64             `json:"website_id"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Query     string            `json:"query,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	// Body is present only for a route hook on a POST, and only up to the
	// host's limit. A plugin cannot ask for more.
	//
	// A multipart submission arrives here as an ordinary encoded form: the host
	// takes the files out and leaves the fields, so a plugin written before
	// attachments existed reads exactly what it read before.
	Body string `json:"body,omitempty"`
	// Files are the attachments the host is holding for this request.
	//
	// The BYTES are not here and never will be. A plugin that could pull a
	// five-megabyte file into its linear memory would be a way to exhaust a
	// small node with one request — the same reason the body is bounded at 256
	// KB. What a plugin gets is the name, the kind and the size, which is
	// everything it needs in order to decide.
	Files []AttachedFile `json:"files,omitempty"`
	// Lang is the language this request is answered in, the same question
	// ContentIn.Lang answers for a page.
	Lang string `json:"lang,omitempty"`
}

// AttachedFile is one file the host has taken in and not yet stored.
//
// Checked already — magic bytes, the SVG scanner, the size for its kind — and
// held in memory. Nothing is on the disk until the plugin says so in its
// answer, which is what lets a contact form run its spam traps first: a robot
// with a five-megabyte attachment otherwise fills the disk whatever the traps
// decide.
type AttachedFile struct {
	// Field is the form field it arrived in.
	Field string `json:"field"`
	// Name is what the sender's computer called it.
	Name string `json:"name"`
	// MimeType is what the bytes say, never what the browser claimed.
	MimeType string `json:"mime_type"`
	// Size is the bytes actually read.
	Size int64 `json:"size"`
	// Refused says the host would not take this one, and why. The file is not
	// held: what the plugin has is the reason, to show the sender.
	Refused string `json:"refused,omitempty"`
}

// RequestOut is how a plugin answers, or declines to.
type RequestOut struct {
	// Handled false means the host carries on as if the plugin had not run.
	Handled bool `json:"handled"`
	Status  int  `json:"status,omitempty"`
	// Location turns the answer into a redirect.
	Location string            `json:"location,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     string            `json:"body,omitempty"`
	// ContentType defaults to text/html; charset=utf-8.
	ContentType string `json:"content_type,omitempty"`
}

// AdminIn is what the admin hook receives.
type AdminIn struct {
	WebsiteID int64 `json:"website_id,omitempty"`
	// Method, Path and Form let a plugin's screen be a form that posts to
	// itself. The host has already checked the CSRF token and the role.
	Method string              `json:"method"`
	Path   string              `json:"path"`
	Form   map[string][]string `json:"form,omitempty"`
	// Query is the address's query string. Without it a plugin screen has no
	// way to have a second view: every link back to itself would look the
	// same, so "edit this one" would have to be a button, and a list of ten
	// things would be ten buttons that all say "edit".
	Query string `json:"query,omitempty"`
	// ReadOnly is true when the person on the screen may not change what the
	// public sees at once: they lack the publishing right. A plugin that
	// declares respects_read_only in its manifest refuses such writes itself
	// and draws no control for them; the host cannot tell which of a plugin's
	// writes reach the public site, only the plugin can. Omitted when false,
	// so an older guest sees nothing new.
	ReadOnly bool `json:"read_only,omitempty"`
}

// AdminOut is the plugin's screen.
//
// HTML rather than a template: the plugin does not get to reach into the
// admin's own templates, and what it returns is sanitised before it is placed.
type AdminOut struct {
	Title string `json:"title,omitempty"`
	HTML  string `json:"html"`
	// Redirect sends the operator somewhere after a successful form post, so a
	// reload does not repeat it.
	Redirect string `json:"redirect,omitempty"`
	// Flash is shown once above the screen.
	Flash      string `json:"flash,omitempty"`
	FlashError bool   `json:"flash_error,omitempty"`
	// Download hands the operator a file instead of drawing the screen.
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

// EventIn is what the event hook receives. It cannot change anything, which is
// what makes it safe to deliver after the fact.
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

// The privacy hook's operations. The host asks; only the
// plugin knows the shape of what it stored, so only the plugin can answer.
const (
	// PrivacyFind returns the records that belong to an address, in any
	// letter case. The host runs it read-only (see Manager.Privacy).
	PrivacyFind = "find"
	// PrivacyErase removes the records under Keys — keys the plugin's own
	// find returned — or reduces them to what the law asks to keep, and says
	// what it kept and until when.
	PrivacyErase = "erase"
	// PrivacyCorrect sets one field of one record.
	PrivacyCorrect = "correct"
	// PrivacyExpire deletes the records of one kind that came in before
	// Before, at most Limit of them per call.
	PrivacyExpire = "expire"
)

// The kinds a privacy record belongs to. They are the retention kinds of
// internal/dsr: the operator's period for the kind decides when expire runs.
const (
	PrivacyKindFormSubmission = "form_submission"
	PrivacyKindOrder          = "order"
)

// PrivacyIn is the host's question to the privacy hook. Op says which
// operation; the other fields are the ones that operation reads.
//
// Times are RFC 3339 in UTC.
type PrivacyIn struct {
	Op string `json:"op"`
	// Email is what find looks for, trimmed by the host. correct reads it
	// too, when given, as the address the operator is replacing — a record
	// may carry it in more than one place.
	Email string `json:"email,omitempty"`
	// Keys are the records erase removes. The host only passes keys the
	// plugin's own find returned; the plugin still refuses one that is not
	// among its records, before it deletes anything.
	Keys []string `json:"keys,omitempty"`
	// Key, Field and Value are correct's: one record, one field, the new
	// value.
	Key   string `json:"key,omitempty"`
	Field string `json:"field,omitempty"`
	Value string `json:"value,omitempty"`
	// Kind and Before are expire's: the records of this kind that came in
	// before this point in time.
	Kind   string `json:"kind,omitempty"`
	Before string `json:"before,omitempty"`
	// RetainUntil is the date until which a record that erase reduces rather
	// than deletes has to be kept, computed by the host from the website's
	// own retention period. The plugin stores it with the record, so the
	// answer given to the person stays true when the period changes later.
	RetainUntil string `json:"retain_until,omitempty"`
	// Limit bounds expire. A plugin caps it itself as well, so that one call
	// stays inside CallTimeout; More in the answer says there is more to do.
	Limit int `json:"limit,omitempty"`
}

// PrivacyField is one value of a record.
type PrivacyField struct {
	// Name is the stable key the export uses ("name", "email").
	Name string `json:"name"`
	// Label is what the screen shows, already in the operator's language.
	Label string `json:"label"`
	Value string `json:"value"`
}

// PrivacyRecord is one thing a plugin keeps about the person.
type PrivacyRecord struct {
	// Key is the plugin's storage key, unique within the plugin and website.
	Key string `json:"key"`
	// Kind is one of the PrivacyKind constants, the kinds the retention job
	// expires. A find answer with any other kind fails the plugin's search
	// (dsr.ErrUnknownKind): such a record would never expire.
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Time is when the record came in.
	Time   string         `json:"time"`
	Fields []PrivacyField `json:"fields,omitempty"`
	// Correctable names the fields correct accepts for this record.
	Correctable []string `json:"correctable,omitempty"`
	// MediaIDs are files that belong to the record. They are a claim, not a
	// fact: the host deletes only a file stored for this plugin on this
	// website (files.keep, media.Store.DeleteOwned), so a plugin cannot reach
	// another website's file, the operator's own — the logo, an image on a
	// page — or another plugin's by naming its id.
	MediaIDs []int64 `json:"media_ids,omitempty"`
	// Erased marks a record already reduced to what the law asks to keep.
	Erased bool `json:"erased,omitempty"`
	// RetainUntil is, for an erased record, the date the plugin stored at
	// its erasure (RFC 3339): what the person was told it is kept until.
	RetainUntil string `json:"retain_until,omitempty"`
}

// PrivacyKept is a record erase reduced instead of deleting.
type PrivacyKept struct {
	Key string `json:"key"`
	// Fields are the stable names of what stayed.
	Fields []string `json:"fields"`
	// Until is the date the plugin stored with the record.
	Until string `json:"until"`
}

// PrivacyOut is the plugin's answer. Each operation fills its own part.
type PrivacyOut struct {
	// Records are find's answer, and correct's record as it now stands.
	Records []PrivacyRecord `json:"records,omitempty"`
	// Deleted counts the records erase or expire removed.
	Deleted int `json:"deleted,omitempty"`
	// Kept lists the records erase reduced.
	Kept []PrivacyKept `json:"kept,omitempty"`
	// MediaIDs are the files of the removed records, for the host to delete —
	// a claim like PrivacyRecord.MediaIDs, checked the same way.
	MediaIDs []int64 `json:"media_ids,omitempty"`
	// More is expire saying it stopped at the limit and there is more.
	More bool `json:"more,omitempty"`
	// Error is the plugin's refusal. The guest's other hooks turn an error
	// into a log line and an empty answer, which for this hook would read as
	// "nothing found"; the SDK puts it here instead, and the host returns it
	// as ErrPrivacyFailed. Deleted, Kept and MediaIDs of a failed answer are
	// what the plugin did before it failed, and come back with the error;
	// its Records are dropped.
	Error string `json:"error,omitempty"`
}
