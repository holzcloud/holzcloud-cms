// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Package plugin reads, validates and stores the extensions a site runs.
//
// A plugin is a WebAssembly module plus a manifest, packed in a zip. It is
// uploaded in the admin, switched on and off, and removed again — no compiler,
// no rebuilt binary, no forked source tree.
//
// WebAssembly rather than Go's own plugin package: that one needs cgo, dynamic
// linking and a guest built by the exact same toolchain, none of which survives
// a static cross-compile without cgo. A wasm module has no such tie, and it
// runs in a sandbox that cannot read the disk, open a socket or call the
// database except through the host functions this package hands it.
package plugin

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ABIVersion is the calling convention this build speaks.
//
// A plugin names the version it was built against and is refused if it does not
// match. Loading a module that expects a different memory layout would not fail
// with an error — it would read the wrong bytes and behave strangely, which is
// the one outcome worth any amount of strictness to avoid.
const ABIVersion = 1

// ManifestName is the file every package must open with.
const ManifestName = "plugin.json"

// ModuleName is the WebAssembly module inside the package.
const ModuleName = "plugin.wasm"

// AssetDir holds files served verbatim under /plugin-assets/<id>/.
const AssetDir = "assets/"

// MigrationDir holds the plugin's own SQL, applied when it is installed.
const MigrationDir = "migrations/"

// LicenseName is the one optional file at the root besides the manifest and
// the module: the licence texts the module must travel with. A compiled Go
// guest contains the Go runtime, whose licence asks for its text with every
// binary copy, and a zip passed on by hand has nowhere else to carry it. It is
// kept beside the installed module and never served.
const LicenseName = "LICENSE"

// Manifest is what the package declares about itself.
type Manifest struct {
	// ID is the stable name. It is the key everywhere: the table prefix, the
	// asset path, the admin route. Renaming one is installing a different
	// plugin, which is why it may never be derived from the display name.
	ID string `json:"id"`
	// ABI is the calling convention the module was built against.
	ABI int `json:"abi"`

	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	// URL points at the plugin's own page. It is shown as a link and never
	// fetched: this server loads nothing from anywhere at runtime.
	URL string `json:"url,omitempty"`
	// License is informational, for the admin who has to answer for what runs
	// on their machine.
	License string `json:"license,omitempty"`

	// Hooks are the points the module wants to be called at. A hook that is
	// not declared is never dispatched, so a plugin costs nothing at the
	// places it does not touch.
	Hooks []string `json:"hooks,omitempty"`
	// Routes are public paths the plugin answers. They are claimed at install
	// time so a collision is refused while it can still be undone, rather than
	// discovered when two plugins both think they own /suche.
	Routes []string `json:"routes,omitempty"`
	// Permissions are what the plugin may reach. Anything not listed is
	// refused by the host, not merely undocumented.
	Permissions []string `json:"permissions,omitempty"`

	// Admin describes the entry in the admin sidebar, if the plugin has one.
	Admin *AdminEntry `json:"admin,omitempty"`

	// Lang translates the three strings above that an operator reads: Name,
	// Description and Admin.Label. Keyed by language tag, then by the source
	// string — the same scheme a theme's lang/<tag>.json uses, because it is
	// the same rule: the sentence is the key, there are no invented
	// identifiers, and a key that is missing falls back to the sentence.
	//
	// Inside the manifest rather than in a lang/ directory of its own, and that
	// is about this case and not about taste. A theme has dozens of words,
	// written into different templates at different times, and a file per
	// language is what keeps them readable. A plugin has three, all declared
	// here already — a second file to hold three lines is a second file to
	// forget. It is also what the host reads BEFORE the module exists, which is
	// exactly when these three are needed: the sidebar is drawn whether or not
	// the plugin has ever been called.
	//
	// The operator's language and never the visitor's. sdk.T answers in the
	// operator's language on an admin request and in the page's on a public
	// one, because those are different questions; these three strings only ever
	// appear in the admin, so only one of the two can apply.
	//
	// A manifest with no lang at all is exactly the manifest this program
	// accepted before v2.3.
	Lang map[string]map[string]string `json:"lang,omitempty"`
}

// Text translates one of this manifest's own strings into lang.
//
// Falls back to the string itself: an unknown language, a language that carries
// only some of the three, and a plugin with no catalogue all end at the source
// sentence. That is the theme rule as well — "the operator's word, the theme's,
// then the key itself" — with the middle step absent here, because a plugin's
// name is not something a website operator overrides.
func (m Manifest) Text(lang, s string) string {
	if s == "" || m.Lang == nil {
		return s
	}
	if out, ok := m.Lang[lang][s]; ok && out != "" {
		return out
	}
	// A regional tag falls back to its base language before it falls back to
	// the source: de-CH asks de, which is how every other catalogue in this
	// program behaves and the reason a Swiss operator does not suddenly read
	// English plugin names.
	if base, _, ok := strings.Cut(lang, "-"); ok {
		if out, ok := m.Lang[base][s]; ok && out != "" {
			return out
		}
	}
	return s
}

// NameIn, DescriptionIn and AdminLabelIn are the three callers there are.
//
// Named rather than left to Text at every call site, so that adding a fourth
// translatable string is one change here and not a search through the admin.
func (m Manifest) NameIn(lang string) string { return m.Text(lang, m.Name) }

// DescriptionIn is the sentence under the name on /admin/plugins.
func (m Manifest) DescriptionIn(lang string) string { return m.Text(lang, m.Description) }

// AdminLabelIn is what the sidebar says, empty for a plugin with no screen.
func (m Manifest) AdminLabelIn(lang string) string {
	if m.Admin == nil {
		return ""
	}
	return m.Text(lang, m.Admin.Label)
}

// TranslatableStrings is the three, in a fixed order, skipping the empty ones.
//
// Exported because the check that the shipped plugins carry their four
// languages has to ask what there is to carry, and a list spelled out a second
// time in a test is a list that stops matching.
func (m Manifest) TranslatableStrings() []string {
	var out []string
	for _, s := range []string{m.Name, m.Description, m.AdminLabel()} {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// AdminLabel is the untranslated label, empty for a plugin with no screen.
func (m Manifest) AdminLabel() string {
	if m.Admin == nil {
		return ""
	}
	return m.Admin.Label
}

// AdminEntry is a plugin's own screen in the admin.
type AdminEntry struct {
	// Label is what the sidebar says.
	Label string `json:"label"`
	// PerWebsite puts the screen under a website rather than beside the
	// global settings. Most plugins are about one site's content.
	PerWebsite bool `json:"per_website,omitempty"`
	// AdminOnly keeps editors out. A plugin that touches settings rather than
	// content says so here.
	AdminOnly bool `json:"admin_only,omitempty"`
	// RespectsReadOnly is the plugin's promise to read AdminIn.ReadOnly and
	// refuse its own public-changing writes to somebody without the publishing
	// right. Without it the host refuses every POST of such a person to the
	// screen, disables the screen's controls and runs that person's GETs
	// read-only (see ReadOnly): the host cannot tell a write that changes the
	// public site from one that does not, so it fails closed — for a link as
	// much as for a form.
	RespectsReadOnly bool `json:"respects_read_only,omitempty"`
}

// Hooks the host dispatches. A plugin declares the ones it wants.
const (
	// HookContent filters a page's HTML before it is sent. This is where a
	// marker in the text becomes something else.
	HookContent = "content"
	// HookRequest runs before a public request is routed and may answer it
	// outright — a redirect, a 410, a page of its own.
	HookRequest = "request"
	// HookNotFound runs only when the core found nothing, just before the 404
	// page, and may answer instead.
	//
	// Separate from HookRequest because of what it costs: a request hook is
	// dispatched on every page view, so a plugin that only cares about addresses
	// that do not exist would pay a call per visitor to say nothing. Here it
	// pays one per miss. It is the hook a redirect table wants.
	HookNotFound = "notfound"
	// HookRoute answers one of the paths the manifest claims.
	HookRoute = "route"
	// HookAdmin renders the plugin's own admin screen.
	HookAdmin = "admin"
	// HookEvent is told that something happened. It cannot change the outcome,
	// which is what makes it safe to run after the fact.
	HookEvent = "event"
	// HookPrivacy answers the operator's questions about one person's data:
	// which records belong to an address, erase them, correct
	// one field, delete what is older than the retention period. The four
	// operations are the Privacy* constants in abi.go.
	//
	// A hook rather than the host reading plugin_store, because the plugin is
	// the only one who knows the shape of what it stored. A plugin that keeps
	// data for a website and does not declare this hook is named on the
	// Privacy screen as not searched, with how many entries it holds — never
	// silently left out. find runs read-only: the host refuses its writes and
	// treats an attempted one as a failed answer.
	HookPrivacy = "privacy"
)

// Permissions a plugin can ask for.
const (
	// PermStore is the plugin's own key/value space. Every plugin that keeps
	// anything needs it, and it can never see another plugin's keys.
	PermStore = "store"
	// PermPagesRead allows reading published pages of the current website.
	PermPagesRead = "pages:read"
	// PermPagesWrite allows creating and changing pages.
	PermPagesWrite = "pages:write"
	// PermMediaRead allows listing and reading media metadata.
	PermMediaRead = "media:read"
	// PermSettings allows reading the website's settings.
	PermSettings = "settings"
	// PermLog allows writing to the server log.
	PermLog = "log"
	// PermNotify allows sending one notification to the operator of the
	// website — and to nobody else.
	//
	// The recipient is never the plugin's to choose. A plugin that could name
	// an address would be a mail relay with a web interface, and the first
	// thing found on the internet would use it to send someone else's spam.
	PermNotify = "notify"
	// PermConfirm allows ONE message to go to the person the notification is
	// about, and to nobody else.
	//
	// This is the narrowest shape that still does the job. A free choice of
	// recipient is a mail relay: a loop that sends a thousand messages to a
	// thousand addresses. What this allows is one message, beside a
	// notification to the operator, to the single address that notification
	// already carries as its ReplyTo — the person who wrote the enquiry. The
	// plugin cannot name a second address and cannot send it without also
	// sending the notification.
	//
	// What that message says is the host's business. For a visitor it is a
	// fixed receipt and not the operator's message: an address in a form is
	// whatever somebody typed, and a copy of the enquiry would carry their
	// words to it. The host limits how many one mailbox and one network get.
	// Only an answer sent from the plugin's admin screen goes out in the words
	// the plugin hands over (NotifyArg.ConfirmBody).
	//
	// And it is switched off until the operator switches it on, per website.
	// That is the part that matters: the plugin asks, the operator decides, and
	// an operator who has not thought about it has not enabled it.
	//
	// What it is for: a person who writes to a farm shop through a form gets
	// nothing back today. They do not know whether it arrived, so they write
	// again, or they telephone, or they assume the shop is shut.
	PermConfirm = "confirm"
	// PermAttach allows a plugin to keep the files that came in with a request
	// it is answering — and nothing else about media.
	//
	// Narrower than "may write media", and the narrowness is the point. A
	// plugin with this cannot upload a file of its own, cannot reach into the
	// media of another website, and cannot read back a single byte of what it
	// kept: what it gets is an id. What it CAN do is turn an attachment on its
	// own form into a file in this website's media, which is the one thing a
	// contact form needs.
	//
	// The host has already checked the file — magic bytes rather than the
	// browser's claim, the SVG scanner, the size for its kind — and is holding
	// it in memory. Nothing reaches the disk until the plugin asks, so a
	// submission the spam traps refuse leaves nothing behind.
	PermAttach = "attach"
	// PermRender allows drawing a public page in the website's own theme.
	//
	// Its own permission rather than a free operation, because it is the one
	// that puts a plugin's markup in front of visitors: a manifest asking for it
	// is a plugin that appears on the public site, and that should be visible
	// before it is switched on, not after.
	PermRender = "render"
)

var (
	knownHooks = map[string]bool{
		HookContent: true, HookRequest: true, HookRoute: true,
		HookAdmin: true, HookEvent: true, HookNotFound: true,
		HookPrivacy: true,
	}
	knownPermissions = map[string]bool{
		PermStore: true, PermPagesRead: true, PermPagesWrite: true,
		PermMediaRead: true, PermSettings: true, PermLog: true,
		PermRender: true, PermNotify: true, PermConfirm: true,
		PermAttach: true,
	}
	// reID is deliberately narrower than a slug: it becomes a table prefix and
	// a path segment, and a name that needs quoting in either is a name that
	// will eventually be quoted wrong.
	reID      = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	reVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([.\-+][0-9A-Za-z.\-]+)?$`)
)

// reservedIDs are names the host owns. A plugin taking one would shadow a
// built-in route or an admin screen and be unreachable, or worse, reachable.
var reservedIDs = map[string]bool{
	"admin": true, "core": true, "holzcloud": true, "system": true,
	"media": true, "assets": true, "plugin": true, "plugins": true,
}

// reservedRoutes are the paths the server already answers. A plugin claiming
// one would never be called, because the built-in route is registered first —
// a failure with no error message anywhere, which is the kind worth refusing.
var reservedRoutes = map[string]bool{
	"/": true, "/admin": true, "/media": true, "/assets": true, "/t": true,
	"/healthz": true, "/readyz": true, "/sitemap.xml": true, "/robots.txt": true,
	"/feed.xml": true, "/freischalten": true, "/vorschau": true,
	"/plugin-assets": true,
}

// MaxManifestBytes bounds the manifest inside a package.
const MaxManifestBytes = 64 << 10

// ParseManifest reads and checks a manifest.
//
// Unknown fields are refused. The manifest is written by hand by whoever built
// the plugin, and a mistyped key would otherwise be dropped in silence: a
// plugin that declared "permissons" would install, run, and fail at the first
// call with a permission error nobody can explain.
func ParseManifest(data []byte) (*Manifest, error) {
	if len(data) > MaxManifestBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", ManifestName, MaxManifestBytes)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()

	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestName, err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate checks everything that can be checked without running the module.
//
// Its sentences are English and go through no catalogue, deliberately: they are
// the detail of a technical refusal, addressed to whoever wrote the
// manifest.json, and they reach an operator only as the tail of "Installing
// failed: %s" — a frame that IS translated. A plugin author reads their own
// manifest's field names in this file, and a message that named them in four
// languages would say less, not more.
func (m *Manifest) Validate() error {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if !reID.MatchString(m.ID) {
		add("the id %q is not allowed: lower-case letters, digits and hyphens, beginning with a letter", m.ID)
	}
	if reservedIDs[m.ID] {
		add("the id %q is reserved for the system", m.ID)
	}
	if m.ABI != ABIVersion {
		add("the plugin is built for interface %d, this version speaks %d", m.ABI, ABIVersion)
	}
	if strings.TrimSpace(m.Name) == "" {
		add("the display name is missing")
	}
	if len(m.Name) > 80 {
		add("the display name is longer than 80 characters")
	}
	if !reVersion.MatchString(m.Version) {
		add("the version %q is not a version number of the form 1.2.3", m.Version)
	}
	if len(m.Description) > 500 {
		add("the description is longer than 500 characters")
	}
	// http and https only: the value ends up in an href, and javascript: in a
	// link the admin clicks is the oldest trick against an admin.
	if m.URL != "" && !strings.HasPrefix(m.URL, "https://") && !strings.HasPrefix(m.URL, "http://") {
		add("the address %q is not an http or https address", m.URL)
	}

	for _, h := range m.Hooks {
		if !knownHooks[h] {
			add("there is no hook %q", h)
		}
	}
	for _, p := range m.Permissions {
		if !knownPermissions[p] {
			add("there is no permission %q", p)
		}
	}
	if len(m.Hooks) == 0 && len(m.Routes) == 0 {
		add("the plugin names neither a hook nor an address and could never be called")
	}

	seen := map[string]bool{}
	for _, r := range m.Routes {
		switch {
		case !strings.HasPrefix(r, "/"):
			add("the address %q does not begin with a slash", r)
		case strings.Contains(r, ".."), strings.Contains(r, "//"):
			add("the address %q is not allowed", r)
		case reservedRoutes[strings.TrimSuffix(r, "/")]:
			add("the address %q already belongs to the server", r)
		case seen[r]:
			add("the address %q stands twice", r)
		}
		seen[r] = true
	}

	if m.Admin != nil {
		if strings.TrimSpace(m.Admin.Label) == "" {
			add("the admin entry has no label")
		}
		if len(m.Admin.Label) > 40 {
			add("the label in the admin is longer than 40 characters")
		}
		if !m.Declares(HookAdmin) {
			add("the plugin wants an entry in the admin but does not have the hook %q", HookAdmin)
		}
	}
	if len(m.Routes) > 0 && !m.Declares(HookRoute) {
		add("the plugin claims addresses but does not have the hook %q", HookRoute)
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("%s: %s", ManifestName, strings.Join(problems, "; "))
}

// Declares reports whether the plugin asked for a hook.
func (m *Manifest) Declares(hook string) bool {
	for _, h := range m.Hooks {
		if h == hook {
			return true
		}
	}
	return false
}

// Allows reports whether the plugin asked for a permission.
func (m *Manifest) Allows(perm string) bool {
	for _, p := range m.Permissions {
		if p == perm {
			return true
		}
	}
	return false
}
