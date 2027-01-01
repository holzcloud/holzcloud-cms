// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// The addresses of the administration that take files.
//
// Every other request is held to web.MaxFormBytes, and to
// web.MaxSignedInFormBytes with a valid session. A form with files that is
// added to a template without an entry here is refused above that, and
// TestAnUploadWithoutAValidSessionGoesToTheSignIn fails on it.

// wordPressMaxUpload is what a WordPress export may be. The file is text
// without images; ten megabytes is more than any of them and little enough for
// a small server.
const wordPressMaxUpload = 10 << 20

// mediaUploadLimit allows maxUploadFiles images, or one video, whichever is
// larger. Each file is then held to the limit for its own kind by media.Check.
func (h *Handler) mediaUploadLimit() int64 {
	return max(h.cfg.MaxMediaSize*maxUploadFiles, h.cfg.MaxVideoSize)
}

// bundleUploadLimit is for a website archive, which is bigger than a single
// upload: it holds every photo of a site. Ten times the media limit is generous
// and still bounded.
func (h *Handler) bundleUploadLimit() int64 { return h.cfg.MaxMediaSize * 10 }

// uploadRoute is one address that takes files: how much the whole request may
// carry, and where somebody who sent more is taken back to.
type uploadRoute struct {
	limit int64
	back  func(*http.Request) string
}

func backTo(path string) func(*http.Request) string {
	return func(*http.Request) string { return path }
}

// uploadRoutes is keyed by the exact pattern the route is registered with.
func (h *Handler) uploadRoutes() map[string]uploadRoute {
	return map[string]uploadRoute{
		"POST /admin/websites/{id}/media/upload": {h.mediaUploadLimit(),
			func(r *http.Request) string { return strings.TrimSuffix(r.URL.Path, "/upload") }},
		"POST /admin/websites/import":           {h.bundleUploadLimit(), backTo("/admin/websites")},
		"POST /admin/websites/import-wordpress": {wordPressMaxUpload, backTo("/admin/websites")},
		"POST /admin/websites/import-csv":       {csvMaxUpload, backTo("/admin/websites")},
		"POST /admin/plugins/upload":            {plugin.MaxTotalBytes, backTo("/admin/plugins")},
		"POST /admin/templates/upload":          {h.cfg.MaxTemplateSize, backTo("/admin/templates/upload")},
		"POST /admin/marke":                     {2 * branding.MaxLogoBytes, backTo("/admin/marke")},
		"POST /admin/sprachen":                  {2 * i18n.MaxFileBytes, backTo("/admin/sprachen")},
	}
}

// UploadRule is the web.LimitBody rule of the protected administration. mux is
// asked which pattern a request matches, so that the route table stays the only
// matcher.
//
// More than web.MaxFormBytes is allowed only with a valid session, on an upload
// address as much as anywhere else. The rule runs in front of the CSRF
// protection and of RequireAuth, so it looks the account up itself; what may be
// done with the request is still decided by those two and by what follows them.
func (h *Handler) UploadRule(mux *http.ServeMux) func(*http.Request) web.BodyRule {
	routes := h.uploadRoutes()
	account := NewUserLookup(h.db)
	// The refusal runs outside the language middleware of the router, and its
	// message has to be in the operator's language all the same.
	language := i18n.Middleware(NewLanguageLookup(h.sm, h.db))
	// An expired session is the usual reason to end up without one.
	signIn := http.RedirectHandler("/admin/login", http.StatusSeeOther)
	formTooLarge := language(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		web.RefuseLargeForm(w, r, i18n.Lang(r.Context()))
	}))

	signedIn := func(r *http.Request) bool {
		userID := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID)
		if userID == 0 {
			return false
		}
		_, found, err := account(r.Context(), userID)
		if err != nil {
			slog.Error("session check before a large request failed", "err", err, "user_id", userID)
		}
		return err == nil && found
	}

	return func(r *http.Request) web.BodyRule {
		_, pattern := mux.Handler(r)
		route, upload := routes[pattern]
		if !signedIn(r) {
			if upload {
				return web.BodyRule{TooLarge: signIn}
			}
			return web.BodyRule{}
		}
		if !upload {
			return web.BodyRule{Limit: web.MaxSignedInFormBytes,
				FormLimit: web.MaxSignedInFormBytes, TooLarge: formTooLarge}
		}

		back := route.back(r)
		return web.BodyRule{
			Limit:     route.limit,
			FormLimit: web.MaxSignedInFormBytes,
			TooLarge: language(http.HandlerFunc(h.ErrHandler(func(w http.ResponseWriter, r *http.Request) error {
				web.SetFlashError(h.sm, r.Context(), "File too large or not selected")
				return h.redirect(w, r, back)
			}))),
		}
	}
}
