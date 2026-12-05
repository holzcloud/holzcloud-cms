// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/locale"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/web"
	"github.com/holzcloud/holzcloud-cms/internal/wording"
)

// The screen where an operator says what their site calls things.
//
// The theme decides what words exist — "Cart", "Search", "Page not found" — and
// ships a translation for each. This screen is where the farm shop says "Korb"
// instead of "Warenkorb" without forking the theme, and the only place the two
// can be told apart: what the theme offers stands beside what the operator made
// of it, in every language the website is published in.

// wordRow is one word on the screen.
type wordRow struct {
	// Key is the theme author's own sentence, which is also what stands in the
	// template. It is shown, because it is the only name the word has.
	Key string
	// Theme is what the theme's own catalogue says in this language, or empty
	// when the theme does not translate it and the key itself is shown.
	Theme string
	// Own is the operator's word, empty when they have not chosen one.
	Own string
	// Untranslated marks a word the theme mints and does not translate in this
	// language. It is the thing worth acting on, so the screen can lead with it.
	Untranslated bool
}

// wordLanguage is one language's worth of rows.
type wordLanguage struct {
	Locale string
	// Name is the language as it calls itself, for somebody who does not read
	// tags.
	Name string
	Rows []wordRow
	// Changed and Untranslated count the rows worth noticing.
	Changed      int
	Untranslated int
}

// wordingData is the screen.
type wordingData struct {
	web.LayoutData
	Website   *domain.Website
	Languages []wordLanguage
	// Stray are overrides for words the current theme does not ask for. They
	// are kept, not deleted: an operator who tries another theme and comes back
	// must find their words again. Saying so is better than either tidying them
	// away or pretending they do the nothing they currently do.
	Stray []wording.Entry
	Limit int
	Used  int
	// ReadOnly is set for somebody without the publishing right: a word is
	// what a visitor reads the moment it is saved, so the words stand in a
	// disabled fieldset and there is no Save.
	ReadOnly bool
}

// HandleWebsiteWording renders the wording screen.
func (h *Handler) HandleWebsiteWording(w http.ResponseWriter, r *http.Request) error {
	ws, err := h.wordingWebsite(r)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	languages, stray, used, err := h.wordingOf(r.Context(), ws)
	if err != nil {
		return err
	}
	data := wordingData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Wording – %s", ws.Name)),
		Website:    ws,
		Languages:  languages,
		Stray:      stray,
		Limit:      wording.MaxKeys,
		Used:       used,
		ReadOnly:   h.readOnly(r),
	}

	data.ActiveNav = "website-design"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "website_wording", data)
}

// wordingOf is what the wording screen shows: every word the theme mints, in
// every language of the website, beside the operator's own; and the operator's
// words the theme no longer asks for. The screen and the AI tool read it from
// here, so the two cannot disagree about what counts as untranslated.
func (h *Handler) wordingOf(ctx context.Context, ws *domain.Website) ([]wordLanguage, []wording.Entry, int, error) {
	keys, themeWords := h.themeVocabulary(ctx, ws)
	own, err := h.wording.All(ctx, ws.ID)
	if err != nil {
		return nil, nil, 0, err
	}
	ownBy := map[string]map[string]string{}
	for _, e := range own {
		if ownBy[e.Locale] == nil {
			ownBy[e.Locale] = map[string]string{}
		}
		ownBy[e.Locale][e.Key] = e.Value
	}

	known := map[string]bool{}
	for _, k := range keys {
		known[k] = true
	}

	var languages []wordLanguage
	for _, loc := range websiteLocales(ws) {
		lang := wordLanguage{Locale: loc, Name: locale.Native(loc)}
		for _, key := range keys {
			theme, translated := themeWords[loc][key]
			row := wordRow{Key: key, Theme: theme, Own: ownBy[loc][key]}
			// The theme translates a key when its catalogue CARRIES it — not
			// when the translation differs from the key. Plenty of words are
			// the same in two languages ("Menu", "Page %d"), and calling those
			// untranslated would nag an operator about work that is done.
			row.Untranslated = !translated || theme == ""
			if row.Own != "" {
				lang.Changed++
			}
			if row.Untranslated {
				lang.Untranslated++
			}
			lang.Rows = append(lang.Rows, row)
		}
		languages = append(languages, lang)
	}

	var stray []wording.Entry
	for _, e := range own {
		if !known[e.Key] {
			stray = append(stray, e)
		}
	}
	return languages, stray, len(own), nil
}

// HandleWebsiteWordingSave takes the screen's form.
//
// Every box is written, including the empty ones: an emptied box is how a
// person says "use the theme's word again", and the store turns that into a
// removal. Doing it the other way round — writing only what is filled in —
// would make a word impossible to give back.
func (h *Handler) HandleWebsiteWordingSave(w http.ResponseWriter, r *http.Request) error {
	ws, err := h.wordingWebsite(r)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}
	// Asked here and not in saveWords, which the MCP wording tool shares.
	if h.refuseReadOnly(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/wording") {
		return nil
	}
	if err := r.ParseForm(); err != nil {
		web.SetFlashError(h.sm, r.Context(), "The form could not be read.")
		return h.redirectToWording(w, r, ws.ID)
	}

	var words []wordInput
	for name, values := range r.Form {
		locale, key, ok := splitWordField(name)
		if !ok {
			continue
		}
		words = append(words, wordInput{Locale: locale, Key: key, Value: values[0]})
	}
	res, err := h.saveWords(r.Context(), ws, words)
	if err != nil {
		return err
	}

	if res.Full {
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r,
			"Not everything was saved: a website may have at most %d words of its own.",
			wording.MaxKeys))
	} else {
		web.SetFlashSuccess(h.sm, r.Context(), "Wording saved.")
	}
	return h.redirectToWording(w, r, ws.ID)
}

// wordInput is one word as a form box or an assistant hands it in. An empty
// value gives the word back to the theme.
type wordInput struct {
	Locale, Key, Value string
}

// wordsSaved is what came of saveWords.
type wordsSaved struct {
	Saved int
	// Skipped are the words for a language the website does not publish in,
	// or that the theme does not ask for.
	Skipped []wordInput
	// Full is set when the website reached wording.MaxKeys and a word was
	// refused for it.
	Full bool
}

// saveWords writes the operator's words, for the screen and for the AI tool.
func (h *Handler) saveWords(ctx context.Context, ws *domain.Website, words []wordInput) (wordsSaved, error) {
	keys, _ := h.themeVocabulary(ctx, ws)
	known := map[string]bool{}
	for _, k := range keys {
		known[k] = true
	}
	allowed := map[string]bool{}
	for _, l := range websiteLocales(ws) {
		allowed[l] = true
	}

	var res wordsSaved
	for _, in := range words {
		// A word for a language the website does not publish in, or for a word
		// the theme does not ask for, is not saved. Both mean the form was
		// built against a different state than the one being saved into —
		// another tab, another theme — and guessing which would write words
		// nobody chose.
		if !allowed[in.Locale] || !known[in.Key] {
			res.Skipped = append(res.Skipped, in)
			continue
		}
		err := h.wording.Set(ctx, ws.ID, in.Locale, in.Key, in.Value)
		switch {
		case err == wording.ErrTooMany:
			res.Full = true
		case err != nil:
			return res, err
		default:
			res.Saved++
		}
	}

	// The render caches a parsed set per website and language with the words
	// baked into its FuncMap. Without this the operator saves, reloads the
	// site, and sees the old word.
	h.loader.InvalidateTemplateCache(ws.ID)
	return res, nil
}

func (h *Handler) redirectToWording(w http.ResponseWriter, r *http.Request, id int64) error {
	http.Redirect(w, r, "/admin/websites/"+strconv.FormatInt(id, 10)+"/wording",
		http.StatusSeeOther)
	return nil
}

// wordingWebsite reads the website out of the path, or nil when there is none.
func (h *Handler) wordingWebsite(r *http.Request) (*domain.Website, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, nil
	}
	return h.domains.GetWebsite(r.Context(), id)
}

// splitWordField reads "w:<locale>:<key>" back apart.
//
// The locale cannot contain a colon and the key can, so the split is on the
// first two and the rest is the key — a sentence with a colon in it is an
// ordinary sentence and must survive the round trip.
func splitWordField(name string) (locale, key string, ok bool) {
	rest, found := strings.CutPrefix(name, "w:")
	if !found {
		return "", "", false
	}
	locale, key, found = strings.Cut(rest, ":")
	if !found || locale == "" || key == "" {
		return "", "", false
	}
	return locale, key, true
}

// themeVocabulary is the words the website's theme mints, and what its own
// catalogues make of them in each language the site is published in.
func (h *Handler) themeVocabulary(ctx context.Context, ws *domain.Website) ([]string, map[string]map[string]string) {
	themeFS := h.loader.ActiveThemeFS(ctx, ws.ID)
	if themeFS == nil {
		return nil, nil
	}
	keys := tmpl.KeysUsed(themeFS)
	sort.Strings(keys)

	words := map[string]map[string]string{}
	for _, loc := range websiteLocales(ws) {
		words[loc] = tmpl.CatalogFor(themeFS, loc)
	}
	return keys, words
}

// websiteLocales is every language the website is published in, its main one
// first.
//
// Website.Locales() is the EXTRA languages — that is what Multilingual() counts
// — so a screen that used it alone would leave out the language most of the
// site is written in. This one was found in the browser: the wording screen
// offered French and not German on a German website with French beside it.
func websiteLocales(ws *domain.Website) []string { return ws.AllLocales() }
