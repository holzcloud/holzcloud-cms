// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/value"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// The Values screen: the short texts a website keeps once and its pages name
// as [[wert:key]]. It follows the snippet screen — one list,
// one form that creates or, opened with ?edit=, changes — because an editor
// who knows one finds the other.
//
// A value is online the moment it is stored: the next response of every page
// that names it carries the new text. So the publishing-right rule
// holds here as on menus and snippets. It is asked in these handlers and
// nowhere below them; internal/value and the MCP tools never ask it, because an
// AI key belongs to no person and follows its own level.

// screenValueListData is what the Values screen renders.
type screenValueListData struct {
	web.LayoutData
	web.FormState
	WebsiteID int64
	Rows      []screenValueRow
	// Form is the create/edit form, re-rendered with what was submitted when
	// a save is refused.
	Form   screenValueForm
	IsEdit bool
	// ReadOnly is somebody without the publishing right: they see the values
	// and may open one, and have nothing to send.
	ReadOnly bool
	// MaxText is the longest text in bytes, for the input's maxlength and the
	// hint beside it.
	MaxText int
	// Undefined are the keys pages or snippets name and this website does not
	// define, each with who names it. Visitors see nothing there.
	Undefined []screenValueUndefined
	// Outside are the markers in page titles, descriptions, product titles
	// and subtitles and menu entries, where values are not replaced and the
	// placeholder prints as written.
	Outside []value.Outside
}

// screenValueUndefined is one key named somewhere and defined nowhere.
type screenValueUndefined struct {
	Key   string
	Users []value.Use
}

// screenValueRow is one value with how often it is named.
type screenValueRow struct {
	value.Value
	// Pages, Products and Snippets count the pages (any language, drafts
	// included, not the wastebasket), the products and the snippets that name
	// the key — the same reading the delete refusal makes.
	Pages    int
	Products int
	Snippets int
}

// screenValueForm is exactly what the form submitted, or the value opened.
type screenValueForm struct {
	ID   int64
	Key  string
	Text string
}

func screenValueFormFromRequest(r *http.Request) screenValueForm {
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	return screenValueForm{
		ID:   id,
		Key:  strings.TrimSpace(r.FormValue("key")),
		Text: r.FormValue("text"),
	}
}

func screenValueListAddress(websiteID int64) string {
	return fmt.Sprintf("/admin/websites/%d/werte", websiteID)
}

// HandleValueList renders the values of a website with the form, and saves
// the form on POST.
func (h *Handler) HandleValueList(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || h.valueStore == nil {
		http.NotFound(w, r)
		return nil
	}
	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			return err
		}
		form := screenValueFormFromRequest(r)
		// An edit names a value by id, and that value must be this website's
		// before anybody is asked about rights: a foreign id is not this
		// person's business and answers 404, as on every scoped screen.
		if form.ID != 0 {
			existing, err := h.valueStore.Get(r.Context(), websiteID, form.ID)
			if err != nil {
				return err
			}
			if existing == nil {
				http.NotFound(w, r)
				return nil
			}
			// The key of an existing value is never taken from the form: a
			// renamed key would empty every sentence that names the old one.
			form.Key = existing.Key
		}
		if h.refuseReadOnly(w, r, screenValueListAddress(websiteID)) {
			return nil
		}
		return h.screenValueSave(w, r, websiteID, ws.Name, form)
	}

	form := screenValueForm{}
	isEdit := false
	if raw := r.URL.Query().Get("edit"); raw != "" {
		id, _ := strconv.ParseInt(raw, 10, 64)
		v, err := h.valueStore.Get(r.Context(), websiteID, id)
		if err != nil {
			return err
		}
		if v != nil {
			form = screenValueForm{ID: v.ID, Key: v.Key, Text: v.Text}
			isEdit = true
		}
	}

	data, err := h.screenValueListData(r, websiteID, ws.Name, form)
	if err != nil {
		return err
	}
	data.IsEdit = isEdit
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "value_list", data)
}

// screenValueSave stores the form, or re-renders it with the reason at the
// field. The store checks the key and the text itself; this only says which
// field a refusal belongs to, in the operator's words.
func (h *Handler) screenValueSave(w http.ResponseWriter, r *http.Request, websiteID int64, websiteName string, form screenValueForm) error {
	var err error
	if form.ID == 0 {
		_, err = h.valueStore.Create(r.Context(), websiteID, form.Key, form.Text)
	} else {
		err = h.valueStore.UpdateText(r.Context(), websiteID, form.ID, form.Text)
	}
	if errors.Is(err, value.ErrNotFound) {
		http.NotFound(w, r)
		return nil
	}
	if err == nil {
		web.SetFlashSuccess(h.sm, r.Context(), "Value saved")
		return h.redirect(w, r, screenValueListAddress(websiteID))
	}

	data, dataErr := h.screenValueListData(r, websiteID, websiteName, form)
	if dataErr != nil {
		return dataErr
	}
	data.IsEdit = form.ID != 0
	if ws, wsErr := h.domains.GetWebsite(r.Context(), websiteID); wsErr == nil {
		data.CurrentWebsite = ws
	}
	// Each sentence is written out at its own Add, so the catalogue tool sees
	// every one of them.
	switch {
	case errors.Is(err, value.ErrBadKey):
		data.Errors.Add("key", "Lower-case letters, digits, hyphen and underscore only.")
	case errors.Is(err, value.ErrKeyTaken):
		data.Errors.Add("key", "That key is already used by another value.")
	case errors.Is(err, value.ErrTextEmpty):
		data.Errors.Add("text", "Please enter a text.")
	case errors.Is(err, value.ErrTextTooLong):
		data.Errors.Add("text", "The text is longer than 400 bytes.")
	case errors.Is(err, value.ErrTextInvalid):
		data.Errors.Add("text", "The text must be one line, without line breaks, control characters or invisible characters.")
	case errors.Is(err, value.ErrTextMarker):
		data.Errors.Add("text", "A value cannot contain [ or ].")
	default:
		return err
	}
	return web.RenderFormError(w, h.templates, r, "value_list", data)
}

// screenValueListData loads the list and how often each value is named.
func (h *Handler) screenValueListData(r *http.Request, websiteID int64, websiteName string, form screenValueForm) (screenValueListData, error) {
	data := screenValueListData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Values – %s", websiteName)),
		FormState:  web.NewFormState(),
		WebsiteID:  websiteID,
		Form:       form,
		ReadOnly:   h.readOnly(r),
		MaxText:    value.MaxTextBytes,
	}
	data.ActiveNav = "values"

	list, err := h.valueStore.List(r.Context(), websiteID)
	if err != nil {
		return data, err
	}
	report, err := h.valueStore.Report(r.Context(), websiteID)
	if err != nil {
		return data, err
	}
	// Stored in UTC, shown in the website's own zone, like every other time
	// on its screens.
	loc := h.websiteLocation(r, websiteID)
	for _, v := range list {
		v.UpdatedAt = v.UpdatedAt.In(loc)
		row := screenValueRow{Value: v}
		for _, u := range report.Used[v.Key] {
			switch u.Kind {
			case "snippet":
				row.Snippets++
			case "product":
				row.Products++
			default:
				row.Pages++
			}
		}
		data.Rows = append(data.Rows, row)
	}
	for _, key := range report.Undefined {
		data.Undefined = append(data.Undefined, screenValueUndefined{Key: key, Users: report.Used[key]})
	}
	data.Outside = report.Outside
	return data, nil
}

// HandleValueDelete removes a value nobody names any more.
//
// A value a page, a product or a snippet still names is refused, and the
// refusal names them: deleting it would empty every sentence that says it, and the
// editor would hear of it from a visitor. There is no "delete anyway" — the
// placeholders go first. The store makes the check and the delete one
// statement, so a page saved in between cannot slip through.
//
// No hx-confirm on its button: a value in use is refused anyway,
// and an unused one loses a line nobody reads.
func (h *Handler) HandleValueDelete(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || h.valueStore == nil {
		http.NotFound(w, r)
		return nil
	}
	id, err := strconv.ParseInt(r.PathValue("valueID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	back := screenValueListAddress(websiteID)

	// The website is part of the lookup: another website's id finds nothing
	// and answers 404 before anybody is asked about rights.
	v, err := h.valueStore.Get(r.Context(), websiteID, id)
	if err != nil {
		return err
	}
	if v == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, back) {
		return nil
	}

	err = h.valueStore.Delete(r.Context(), websiteID, v.Key)
	var inUse *value.InUseError
	switch {
	case errors.As(err, &inUse):
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r,
			"The value is still used on: %s. Remove the placeholders there first.",
			strings.Join(inUse.Users, ", ")))
		return h.redirect(w, r, back)
	case errors.Is(err, value.ErrChangedMeanwhile):
		web.SetFlashError(h.sm, r.Context(), "The pages, products or snippets changed while the value was being deleted. Please try again.")
		return h.redirect(w, r, back)
	case errors.Is(err, value.ErrNotFound):
		http.NotFound(w, r)
		return nil
	case err != nil:
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "Value deleted")
	return h.redirect(w, r, back)
}
