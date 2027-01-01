// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/ai"
	"github.com/holzcloud/holzcloud-cms/internal/album"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/config"
	"github.com/holzcloud/holzcloud-cms/internal/csvimport"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/kind"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/sharelink"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/term"
	"github.com/holzcloud/holzcloud-cms/internal/tmplmgr"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/value"
	"github.com/holzcloud/holzcloud-cms/internal/web"
	"github.com/holzcloud/holzcloud-cms/internal/wording"
)

// Handler holds dependencies for admin HTTP handlers.
type Handler struct {
	db           *db.DB
	sm           *scs.SessionManager
	templates    *web.PageTemplates
	argon2Params auth.Argon2Params
	domains      *domain.Store
	resolver     *domain.Resolver
	pages        *page.Store
	tmplStore    *tmplmgr.Store
	plugins      *plugin.Manager
	menuStore    *menu.Store
	mediaStore   *media.Store
	// mediaStaging holds the pictures an upload is waiting to hear about: the
	// ones over media.MaxSide, until the operator has answered the question
	// whether to scale them down.
	mediaStaging *media.Staging
	snippets     *snippet.Store
	terms        *term.Store
	// fields are the website's own page fields.
	fields *field.Store
	// csvImports holds an uploaded table between the four screens of the CSV
	// import. Never nil: every one of those screens needs it.
	csvImports *csvimport.Store
	// kinds are the website's own content kinds, beside page and post.
	kinds *kind.Store
	// blockTypes are the website's own block kinds, beside the built-in nine.
	blockTypes *block.Store
	// mail is the outbox. It may be nil, in which case nothing is ever sent
	// and the screens say so.
	mail *mail.Queue
	// aiTokens are the keys an operator hands to their own assistant. Nil means
	// the screen does not exist, which is what a build without it should look
	// like from the outside.
	aiTokens *ai.Store
	// oauth hands keys to assistants that sign in themselves. Nil means the
	// consent page does not exist.
	oauth *ai.OAuth
	// activityStore is the record of what was done here. Nil means nothing is
	// recorded and the screen is not there — see LogActivity.
	activityStore *activity.Store
	// albumStore backs the reusable picture sets. Nil means the album screens
	// are simply not wired and every album route answers 404 — see
	// SetAlbumStore.
	albumStore *album.Store
	// valueStore backs the website's values, the [[wert:key]] a page names.
	// Nil means the values screen and tools have nothing to show — see
	// SetValueStore.
	valueStore *value.Store
	// requests are the website's privacy requests — the opt-outs its "Do Not
	// Sell or Share" page takes. Nil means the opt-out screen answers 404 —
	// see SetRequestStore.
	requests *dsr.Store
	// dataRights finds a person's data across the stores of a website, for
	// the Privacy screen. Nil means that screen answers 404 — see
	// SetDataRights.
	dataRights *dsr.Service
	// products, orders and payments back the shop. Each may be nil, in which
	// case the shop screens do not exist and no shop route answers.
	products *shop.Store
	orders   *shop.OrderStore
	payments *payrexx.Client
	// outbox takes the order confirmations. Nil means nothing is written.
	outbox        *outbox.Store
	share         *sharelink.Signer
	users         *user.Store
	loader        *tmpl.Loader
	cfg           *config.Config
	loginThrottle *auth.LoginThrottle
	clientIP      *web.ClientIPResolver
	// wording is the operator's own words for what a theme calls things.
	wording *wording.Store

	// refusalSeen remembers when a refused single sign-on identity last wrote a
	// protocol row, so a proxy stuck on one cannot grow activity_log without
	// bound. See refuseSSO — the brake is on the writing and never on the
	// refusing, because feeding the sign-in brake from a header a proxy wrote
	// would let it lock out the person it names.
	refusalMu   sync.Mutex
	refusalSeen map[string]time.Time
}

// NewHandler creates an admin handler with the given dependencies.
func NewHandler(database *db.DB, sm *scs.SessionManager, templates *web.PageTemplates, params auth.Argon2Params, domains *domain.Store, resolver *domain.Resolver, pages *page.Store, tmplStore *tmplmgr.Store, menuStore *menu.Store, mediaStore *media.Store, snippets *snippet.Store, terms *term.Store, share *sharelink.Signer, loader *tmpl.Loader, cfg *config.Config, loginThrottle *auth.LoginThrottle, clientIP *web.ClientIPResolver) *Handler {
	// One field store for both: a block kind's fields live in the same table as
	// a page's, and two stores over one table is one cache and one set of rules
	// too many.
	fields := field.NewStore(database)
	return &Handler{
		db:           database,
		sm:           sm,
		templates:    templates,
		argon2Params: params,
		domains:      domains,
		resolver:     resolver,
		pages:        pages,
		tmplStore:    tmplStore,
		menuStore:    menuStore,
		mediaStore:   mediaStore,
		mediaStaging: media.NewStaging(cfg.DataDir),
		snippets:     snippets,
		terms:        terms,
		fields:       fields,
		csvImports:   csvimport.NewStore(database),
		kinds:        kind.NewStore(database),
		blockTypes:   block.NewStore(database, fields),
		share:        share,
		// The admin handlers still carry their own inline SQL for the ordinary
		// user CRUD; this store owns the parts a CLI also needs — password
		// hashing, the last-admin guard and the one-time links.
		users:         user.NewStore(database, params),
		loader:        loader,
		cfg:           cfg,
		loginThrottle: loginThrottle,
		clientIP:      clientIP,
	}
}

// currentUserID returns the signed-in user for authorship columns, or nil when
// there is no session. It is a pointer because created_by and updated_by are
// nullable: a row written by a CLI command or a migration has no author, and
// storing 0 there would point at a user that does not exist.
func (h *Handler) currentUserID(r *http.Request) *int64 {
	id := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID)
	if id == 0 {
		return nil
	}
	return &id
}

// NewUserLookup returns an auth.UserLookup backed by the users table. It is used
// by the RequireAuth middleware to re-validate a session against the database on
// every request.
func NewUserLookup(database *db.DB) auth.UserLookup {
	return func(ctx context.Context, id int64) (string, bool, error) {
		var role string
		err := database.Read.QueryRowContext(ctx,
			`SELECT role FROM users WHERE id = $1`, id).Scan(&role)
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return role, true, nil
	}
}

// NewWebsiteAccessLookup answers "may this person enter this website?" for the
// access middleware.
//
// One short query per request that names a website. An administrator passes
// without a second one: the role is the right to run the installation, and a
// site an administrator may not enter would be a site nobody could repair.
//
// No assignment means every website — see the migration. That is what keeps
// this invisible for an installation that never uses it, and it is why the
// query counts rather than fetches.
func NewWebsiteAccessLookup(database *db.DB) auth.WebsiteAccess {
	return func(ctx context.Context, userID, websiteID int64) bool {
		var role string
		var limited int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT role, websites_limited FROM users WHERE id = $1`, userID).Scan(&role, &limited); err != nil {
			return false
		}
		if role == user.RoleAdmin {
			return true
		}
		var assigned, mine int
		if err := database.Read.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM user_websites WHERE user_id = $1),
			(SELECT COUNT(*) FROM user_websites WHERE user_id = $1 AND website_id = $2)`,
			userID, websiteID).Scan(&assigned, &mine); err != nil {
			return false
		}
		// Every website only for an account that is not limited AND has no
		// rows. Until migration 00052 the second half was the whole test —
		// `assigned == 0 || mine > 0` — and an account whose last row went away
		// (a deleted website, a SetRights that failed half-way, a demotion at
		// the identity provider) became an editor of everything. The first
		// half is the stored answer; the second keeps a row written straight
		// into user_websites, by hand or by some later import, from ever
		// meaning "every website" because nobody set the flag.
		if limited == 0 && assigned == 0 {
			return true
		}
		return mine > 0
	}
}

// NewLanguageLookup answers "which language does this person read?" for the
// language middleware.
//
// One short query on every admin request, deliberately not GetByID: that would
// pull the password hash through the connection on every page view to read one
// column. An unknown or signed-out user yields the empty string, and the
// browser's own wish decides.
func NewLanguageLookup(sm *scs.SessionManager, database *db.DB) func(*http.Request) string {
	return func(r *http.Request) string {
		id := sm.GetInt64(r.Context(), "user_id")
		if id == 0 {
			return ""
		}
		var locale string
		if err := database.Read.QueryRowContext(r.Context(),
			`SELECT locale FROM users WHERE id = $1`, id).Scan(&locale); err != nil {
			return ""
		}
		return locale
	}
}

// ErrHandler wraps a handler function that returns an error into an http.HandlerFunc.
// On error, it logs with slog.Error and returns a 500 status.
//
// An error that wraps auth.ErrBusy is not a defect: every slot of the password
// gate was taken. It is answered 503 with Retry-After, a translated sentence,
// and a Warn line. This is the backstop for every privileged caller that
// simply returns the error (setup, user create, password change, invite and
// reset links, and the page password, which is hashed before the page is
// stored so that a busy gate refuses the whole save); the anonymous callers
// handle ErrBusy themselves.
func (h *Handler) ErrHandler(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			if errors.Is(err, auth.ErrBusy) {
				slog.Warn("password check refused: gate full", "path", web.LogPath(r.URL.Path), "method", r.Method)
				web.RetryAfter(w, auth.BusyRetryAfter)
				http.Error(w, web.T(r, "The server is busy checking other passwords. Please try again in a moment."), http.StatusServiceUnavailable)
				return
			}
			slog.Error("handler error", "err", err, "path", web.LogPath(r.URL.Path), "method", r.Method)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	}
}

// SetPlugins supplies the plugin manager.
//
// Set after construction rather than passed in: the manager needs a runtime
// that needs a store that needs the database, and threading all of it through
// a constructor that already takes seventeen arguments would make the wiring
// harder to read than the feature is worth. A nil manager means the admin
// simply has no plugin screens, which is the right behaviour for a build that
// was compiled without them.
func (h *Handler) SetPlugins(m *plugin.Manager) { h.plugins = m }

// SetMail attaches the outbox, for the same reason and with the same rule: nil
// means nothing is sent and every screen that could send says so plainly.
func (h *Handler) SetMail(q *mail.Queue) { h.mail = q }

// SetAITokens attaches the key store for the assistant connection.
func (h *Handler) SetAITokens(s *ai.Store) { h.aiTokens = s }

// SetAlbumStore attaches the album store, the fifth setter of this shape.
//
// A setter rather than a nineteenth argument to NewHandler: the constructor is
// positional and already eighteen arguments long, and a new one would edit
// every call site including the test router in cmd/holzcloud/main_test.go. Nil
// means the album screens do not exist and every album route answers 404 —
// the same tolerance SetProductStore, SetOrderStore, SetOutbox and
// SetActivityStore already carry.
func (h *Handler) SetAlbumStore(s *album.Store) { h.albumStore = s }

// SetValueStore attaches the value store.
//
// A setter rather than another argument to NewHandler, for the reason
// SetAlbumStore gives. Nil means the values screen and the assistant's value
// tools have nothing to show; a page still saves, and its markers render as
// nothing on the public side.
func (h *Handler) SetValueStore(s *value.Store) { h.valueStore = s }

// SetRequestStore attaches the store of privacy requests.
//
// A setter rather than another argument to NewHandler, for the reason
// SetAlbumStore gives. Nil means the opt-out screen does not exist and both
// its routes answer 404; the public form writes through its own handler and
// is not affected.
func (h *Handler) SetRequestStore(s *dsr.Store) { h.requests = s }

// SetDataRights attaches the privacy search. A setter for the
// reason SetAlbumStore gives; nil means the Privacy screen does not exist and
// its routes answer 404.
func (h *Handler) SetDataRights(s *dsr.Service) { h.dataRights = s }

// SetWording gives the handler the store behind the wording screen.
func (h *Handler) SetWording(s *wording.Store) { h.wording = s }

// Plugins returns the manager, or nil.
func (h *Handler) Plugins() *plugin.Manager { return h.plugins }
