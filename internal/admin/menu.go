// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// menuListData extends LayoutData for the menu list page.
type menuListData struct {
	web.LayoutData
	WebsiteID int64
	Menus     []menu.Menu
	// Languages is the language picker, empty on a website with one language.
	// A menu belongs to a language: a French page with German menu titles is
	// not a French page.
	Languages []languageChoice
	// Website is kept for LanguageName, which has to know the main language to
	// give the empty tag a name.
	Website *domain.Website
	// ReadOnly is true for somebody without the publishing right: the screen
	// opens but offers no change.
	ReadOnly bool
}

// LanguageName is the name of a menu's language, for the listing.
func (d menuListData) LanguageName(stored string) string {
	if name := rowLanguage(d.Website, stored); name != "" {
		return name
	}
	return "–"
}

// menuEditData extends LayoutData for the menu edit page.
type menuEditData struct {
	web.LayoutData
	WebsiteID int64
	Menu      *menu.Menu
	Items     []menuItemNode
	Pages     []page.Page
	// ReadOnly is true for somebody without the publishing right: the editor
	// opens but offers no change.
	ReadOnly bool
}

// menuItemNode is a flat representation of a menu item with depth for indentation.
type menuItemNode struct {
	menu.MenuItem
	Depth int
}

// menuOfWebsite returns the menu named by menuID, but only when it really
// belongs to websiteID. A disagreement yields nil, which every caller turns
// into a 404.
//
// The two ids reach a handler from two different parts of one address and
// nothing so far has made them agree. auth.RequireWebsiteAccess reads the
// leading /admin/websites/<number> and stops there — deliberately, as its own
// comment explains — so it admits anyone who may enter the website in the
// address, whatever menu the rest of the path then names. Without this check a
// person confined to one website reaches every other website's menus by
// keeping their own number in front.
//
// It is a function rather than four copies of an if for the reason the
// middleware states: a rule enforced in several places is a rule that is
// missing from one of them. That is precisely how the item handlers came to
// lack it while the menu handlers above had it.
func (h *Handler) menuOfWebsite(ctx context.Context, websiteID, menuID int64) (*menu.Menu, error) {
	m, err := h.menuStore.GetMenu(ctx, menuID)
	if err != nil {
		return nil, err
	}
	if m == nil || m.WebsiteID != websiteID {
		return nil, nil
	}
	return m, nil
}

// itemOfWebsite returns the item named by itemID, but only when it hangs in the
// named menu and that menu belongs to the named website. Nil means one of the
// three disagreed.
//
// The item handlers used to check item.MenuID != menuID on its own. That is a
// true statement about the item and an empty one about the website: it says the
// entry hangs in the menu that was asked for, never that the menu was the
// caller's to ask about.
func (h *Handler) itemOfWebsite(ctx context.Context, websiteID, menuID, itemID int64) (*menu.MenuItem, error) {
	m, err := h.menuOfWebsite(ctx, websiteID, menuID)
	if err != nil || m == nil {
		return nil, err
	}
	item, err := h.menuStore.GetItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if item == nil || item.MenuID != menuID {
		return nil, nil
	}
	return item, nil
}

// HandleMenuList lists menus for a website.
func (h *Handler) HandleMenuList(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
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

	menus, err := h.menuStore.ListMenus(r.Context(), websiteID)
	if err != nil {
		return err
	}

	data := menuListData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Menus – %s", ws.Name)),
		WebsiteID:  websiteID,
		Menus:      menus,
		Languages:  languageChoices(ws, ""),
		Website:    ws,
		ReadOnly:   h.readOnly(r),
	}
	data.ActiveNav = "menus"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "menu_list", data)
}

// HandleMenuCreate creates a new menu for a website.
func (h *Handler) HandleMenuCreate(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus", websiteID)) {
		return nil
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	created, err := h.createMenu(r.Context(), websiteID, r.FormValue("name"), r.FormValue("location_key"), r.FormValue("sprache"))
	if err != nil {
		if isRefusal(err) {
			web.SetFlashError(h.sm, r.Context(), err.Error())
			http.Redirect(w, r, fmt.Sprintf("/admin/websites/%d/menus", websiteID), http.StatusSeeOther)
			return nil
		}
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action: activity.ActionMenuCreate, EntityType: "menu", EntityID: created.ID, WebsiteID: &websiteID,
		Metadata: map[string]any{"name": created.Name, "key": created.LocationKey},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Menu created")
	redirect := fmt.Sprintf("/admin/websites/%d/menus", websiteID)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", redirect)
		return nil
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
	return nil
}

// HandleMenuEdit shows the menu editor with items.
func (h *Handler) HandleMenuEdit(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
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

	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}

	items, err := h.menuStore.ListItems(r.Context(), menuID)
	if err != nil {
		return err
	}

	// Build flat list with depth for template indentation
	flat := buildFlatTree(items)

	// Load published pages for the page-link dropdown, in the menu's own
	// language: a French menu linking to a German page sends the visitor out of
	// the language they chose, and the address it would build does not exist.
	pages, _, err := h.pages.ListPages(r.Context(), websiteID,
		page.ListFilter{Status: "published", Locale: m.Locale, Sort: "title", Page: 1, PerPage: 500})
	if err != nil {
		return err
	}

	data := menuEditData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Menu %s – %s", m.Name, ws.Name)),
		WebsiteID:  websiteID,
		Menu:       m,
		Items:      flat,
		Pages:      pages,
		ReadOnly:   h.readOnly(r),
	}
	data.ActiveNav = "menus"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "menu_edit", data)
}

// HandleMenuUpdate updates a menu's name and location key.
func (h *Handler) HandleMenuUpdate(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus", websiteID)) {
		return nil
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	// The list renames in place and posts the name alone; a post without a key
	// field keeps the key, because the key is what a theme looks the menu up
	// by and blanking it would take the navigation off the site. A field that
	// is present but empty is still refused by checkMenu.
	key := m.LocationKey
	if _, ok := r.Form["location_key"]; ok {
		key = r.FormValue("location_key")
	}
	back := fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)
	if r.FormValue("back") == "list" {
		back = fmt.Sprintf("/admin/websites/%d/menus", websiteID)
	}

	if err := h.updateMenu(r.Context(), menuID, r.FormValue("name"), key); err != nil {
		if isRefusal(err) {
			web.SetFlashError(h.sm, r.Context(), err.Error())
			http.Redirect(w, r, back, http.StatusSeeOther)
			return nil
		}
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionMenuUpdate,
		EntityType: "menu",
		EntityID:   menuID,
		WebsiteID:  &websiteID,
		Metadata:   map[string]any{"name": strings.TrimSpace(r.FormValue("name")), "key": strings.TrimSpace(key)},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Menu saved")
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", back)
		return nil
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
	return nil
}

// HandleMenuDelete deletes a menu.
func (h *Handler) HandleMenuDelete(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus", websiteID)) {
		return nil
	}

	if err := h.menuStore.DeleteMenu(r.Context(), menuID); err != nil {
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action: activity.ActionMenuDelete, EntityType: "menu", EntityID: menuID, WebsiteID: &websiteID,
		Metadata: map[string]any{"name": m.Name, "key": m.LocationKey},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Menu deleted")
	redirect := fmt.Sprintf("/admin/websites/%d/menus", websiteID)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", redirect)
		return nil
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
	return nil
}

// HandleMenuItemCreate creates a new menu item.
func (h *Handler) HandleMenuItemCreate(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	// Nothing below reads the website again — it only builds the redirect from
	// it — so without this the entry would be hung in whatever menu the address
	// named, on whatever website that menu turned out to belong to.
	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)) {
		return nil
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	back := fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)
	leave := func() {
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", back)
			return
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}

	// The same check the edit form runs. A new entry is handed in empty: it has
	// no page that could count as unchanged, and id zero is nobody's ancestor.
	items, err := h.menuStore.ListItems(r.Context(), menuID)
	if err != nil {
		return err
	}
	in, err := h.checkMenuItem(r.Context(), websiteID, m, &menu.MenuItem{}, items, r.FormValue)
	if err != nil {
		if isRefusal(err) {
			web.SetFlashError(h.sm, r.Context(), err.Error())
			leave()
			return nil
		}
		return err
	}

	// A new entry goes to the end of its group.
	sortOrder := 0
	for _, item := range items {
		if (in.ParentID == nil && item.ParentID == nil) || (in.ParentID != nil && item.ParentID != nil && *in.ParentID == *item.ParentID) {
			if item.SortOrder >= sortOrder {
				sortOrder = item.SortOrder + 1
			}
		}
	}

	if _, err := h.menuStore.CreateItem(r.Context(), menuID, in.ParentID, in.Title, in.ItemType, in.URL, in.PageID, sortOrder); err != nil {
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Entry added")
	leave()
	return nil
}

// menuItemEditData extends LayoutData for the page that edits one entry.
type menuItemEditData struct {
	web.LayoutData
	WebsiteID int64
	Menu      *menu.Menu
	Item      *menu.MenuItem
	Pages     []page.Page
	// Parents are the entries the item may hang below: every entry of the menu
	// except itself and what hangs below it.
	Parents []menuParentChoice
	// SelectedPage and SelectedParent are the ids to mark as chosen, 0 for none.
	SelectedPage, SelectedParent int64
	// ReadOnly is true for somebody without the publishing right: the entry
	// opens with its values in disabled fields and no save.
	ReadOnly bool
}

// menuParentChoice is one line of the parent dropdown, indented by depth.
type menuParentChoice struct {
	ID    int64
	Label string
}

// descendantIDs returns the id of the item and of everything that hangs below
// it, however deep. It walks the parent links over the flat list and survives a
// stored loop, which the public tree code also has to.
func descendantIDs(items []menu.MenuItem, id int64) map[int64]bool {
	out := map[int64]bool{id: true}
	for changed := true; changed; {
		changed = false
		for _, it := range items {
			if it.ParentID != nil && out[*it.ParentID] && !out[it.ID] {
				out[it.ID] = true
				changed = true
			}
		}
	}
	return out
}

// parentCreatesCycle reports whether hanging item id below parentID would make
// it its own ancestor: the parent is the item itself or lies below it.
func parentCreatesCycle(items []menu.MenuItem, id, parentID int64) bool {
	return descendantIDs(items, id)[parentID]
}

// menuItemInput is what the edit form asks for, cleaned up.
type menuItemInput struct {
	Title    string
	ItemType string
	URL      string
	PageID   *int64
	ParentID *int64
}

// checkMenuItem validates one entry, new or edited, against the menu it lives
// in and returns the cleaned values. A new entry is handed in empty. A turned-down input comes back as a refusal whose
// message is a catalogue key.
func (h *Handler) checkMenuItem(ctx context.Context, websiteID int64, m *menu.Menu, item *menu.MenuItem, items []menu.MenuItem, form func(string) string) (menuItemInput, error) {
	in := menuItemInput{
		Title:    strings.TrimSpace(form("title")),
		ItemType: form("item_type"),
		URL:      strings.TrimSpace(form("url")),
	}
	if in.Title == "" {
		return in, refuse(i18n.N("Please give the entry a title"))
	}

	switch in.ItemType {
	case "page":
		in.URL = ""
		pid, err := strconv.ParseInt(form("page_id"), 10, 64)
		if err != nil || pid <= 0 {
			return in, refuse(i18n.N("Please choose a page for the entry"))
		}
		p, err := h.pages.GetPage(ctx, pid)
		if err != nil {
			return in, err
		}
		if p == nil || p.WebsiteID != websiteID || p.DeletedAt != nil {
			return in, refuse(i18n.N("That page does not belong to this website"))
		}
		// The dropdown offers published pages in the menu's language. A page
		// the entry already points at stays acceptable, so that renaming an
		// entry does not fail because its page went back to draft meanwhile.
		unchanged := item.PageID != nil && *item.PageID == pid
		if !unchanged && (p.Status != "published" || p.Locale != m.Locale) {
			return in, refuse(i18n.N("That page cannot be used in this menu"))
		}
		in.PageID = &pid
	case "url":
		if in.URL == "" {
			return in, refuse(i18n.N("Please give the address for the entry"))
		}
		address, ok := menuAddress(in.URL)
		if !ok {
			return in, refuse(i18n.N("This address cannot be linked. Please start it with https://, or with / for a page of this website."))
		}
		in.URL = address
	case "custom":
		in.URL = ""
	default:
		return in, refuse(i18n.N("Invalid kind of menu entry"))
	}

	if raw := form("parent_id"); raw != "" {
		pid, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || pid < 0 {
			return in, refuse(i18n.N("That parent entry is not part of this menu"))
		}
		if pid > 0 {
			if parentCreatesCycle(items, item.ID, pid) {
				return in, refuse(i18n.N("An entry cannot be moved below itself"))
			}
			found := false
			for _, it := range items {
				if it.ID == pid {
					found = true
					break
				}
			}
			if !found {
				return in, refuse(i18n.N("That parent entry is not part of this menu"))
			}
			in.ParentID = &pid
		}
	}
	return in, nil
}

// HandleMenuItemEditForm shows the form that edits one menu entry.
func (h *Handler) HandleMenuItemEditForm(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemID"), 10, 64)
	if err != nil {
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
	item, err := h.itemOfWebsite(r.Context(), websiteID, menuID, itemID)
	if err != nil {
		return err
	}
	if item == nil {
		http.NotFound(w, r)
		return nil
	}
	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}

	items, err := h.menuStore.ListItems(r.Context(), menuID)
	if err != nil {
		return err
	}
	excluded := descendantIDs(items, itemID)
	var parents []menuParentChoice
	for _, n := range buildFlatTree(items) {
		if !excluded[n.ID] {
			parents = append(parents, menuParentChoice{ID: n.ID, Label: strings.Repeat("— ", n.Depth) + n.Title})
		}
	}

	pages, _, err := h.pages.ListPages(r.Context(), websiteID,
		page.ListFilter{Status: "published", Locale: m.Locale, Sort: "title", Page: 1, PerPage: 500})
	if err != nil {
		return err
	}
	// An entry's own page stays selectable even when it is not published.
	if item.PageID != nil {
		listed := false
		for _, p := range pages {
			if p.ID == *item.PageID {
				listed = true
				break
			}
		}
		if !listed {
			if p, err := h.pages.GetPage(r.Context(), *item.PageID); err == nil && p != nil && p.WebsiteID == websiteID {
				pages = append(pages, *p)
			}
		}
	}

	data := menuItemEditData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Edit entry %s – %s", item.Title, m.Name)),
		WebsiteID:  websiteID,
		Menu:       m,
		Item:       item,
		Pages:      pages,
		Parents:    parents,
		ReadOnly:   h.readOnly(r),
	}
	if item.PageID != nil {
		data.SelectedPage = *item.PageID
	}
	if item.ParentID != nil {
		data.SelectedParent = *item.ParentID
	}
	data.ActiveNav = "menus"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "menu_item_edit", data)
}

// HandleMenuItemUpdate saves the edited entry: title, kind, address, page and
// parent. Nothing is written, and nothing logged, unless every field passes.
func (h *Handler) HandleMenuItemUpdate(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	item, err := h.itemOfWebsite(r.Context(), websiteID, menuID, itemID)
	if err != nil {
		return err
	}
	if item == nil {
		http.NotFound(w, r)
		return nil
	}
	m, err := h.menuOfWebsite(r.Context(), websiteID, menuID)
	if err != nil {
		return err
	}
	if m == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)) {
		return nil
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	back := fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)
	leave := func(to string) {
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", to)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}

	items, err := h.menuStore.ListItems(r.Context(), menuID)
	if err != nil {
		return err
	}
	in, err := h.checkMenuItem(r.Context(), websiteID, m, item, items, r.FormValue)
	if err != nil {
		if isRefusal(err) {
			web.SetFlashError(h.sm, r.Context(), err.Error())
			leave(fmt.Sprintf("%s/items/%d/edit", back, itemID))
			return nil
		}
		return err
	}

	// An entry that stays where it is keeps its place; one that moves goes to
	// the end of its new group, as a new entry does.
	sortOrder := item.SortOrder
	sameParent := (in.ParentID == nil && item.ParentID == nil) ||
		(in.ParentID != nil && item.ParentID != nil && *in.ParentID == *item.ParentID)
	if !sameParent {
		sortOrder = 0
		for _, it := range items {
			if it.ID == itemID {
				continue
			}
			if (in.ParentID == nil && it.ParentID == nil) ||
				(in.ParentID != nil && it.ParentID != nil && *in.ParentID == *it.ParentID) {
				if it.SortOrder >= sortOrder {
					sortOrder = it.SortOrder + 1
				}
			}
		}
	}

	if err := h.menuStore.UpdateItemFull(r.Context(), itemID, in.ParentID, in.Title, in.ItemType, in.URL, in.PageID, sortOrder); err != nil {
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action: activity.ActionMenuItemUpdate, EntityType: "menu_item", EntityID: itemID, WebsiteID: &websiteID,
		Metadata: map[string]any{"menu_id": menuID, "item_id": itemID, "title": in.Title},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Entry saved")
	leave(back)
	return nil
}

// HandleMenuItemDelete deletes a menu item.
func (h *Handler) HandleMenuItemDelete(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	item, err := h.itemOfWebsite(r.Context(), websiteID, menuID, itemID)
	if err != nil {
		return err
	}
	if item == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)) {
		return nil
	}

	if err := h.menuStore.DeleteItem(r.Context(), itemID); err != nil {
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Entry deleted")
	redirect := fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", redirect)
		return nil
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
	return nil
}

// HandleMenuItemReorder moves a menu item up or down.
func (h *Handler) HandleMenuItemReorder(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	menuID, err := strconv.ParseInt(r.PathValue("menuID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	itemID, err := strconv.ParseInt(r.PathValue("itemID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	direction := r.URL.Query().Get("direction")
	if direction != "up" && direction != "down" {
		web.SetFlashError(h.sm, r.Context(), "Invalid direction")
		http.Redirect(w, r, fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID), http.StatusSeeOther)
		return nil
	}

	// Get the item to find its parent and sort order
	item, err := h.itemOfWebsite(r.Context(), websiteID, menuID, itemID)
	if err != nil {
		return err
	}
	if item == nil {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)) {
		return nil
	}

	// Get all siblings (same parent)
	allItems, err := h.menuStore.ListItems(r.Context(), menuID)
	if err != nil {
		return err
	}

	var siblings []menu.MenuItem
	for _, it := range allItems {
		sameParent := (item.ParentID == nil && it.ParentID == nil) ||
			(item.ParentID != nil && it.ParentID != nil && *item.ParentID == *it.ParentID)
		if sameParent {
			siblings = append(siblings, it)
		}
	}

	// Find adjacent item
	var adjacentID int64
	for i, sib := range siblings {
		if sib.ID == itemID {
			if direction == "up" && i > 0 {
				adjacentID = siblings[i-1].ID
			} else if direction == "down" && i < len(siblings)-1 {
				adjacentID = siblings[i+1].ID
			}
			break
		}
	}

	if adjacentID > 0 {
		if err := h.menuStore.SwapSortOrder(r.Context(), itemID, adjacentID); err != nil {
			return err
		}
		web.SetFlashSuccess(h.sm, r.Context(), "Order changed")
	}

	redirect := fmt.Sprintf("/admin/websites/%d/menus/%d", websiteID, menuID)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", redirect)
		return nil
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
	return nil
}

// buildFlatTree converts a flat list of menu items into a depth-annotated flat list.
func buildFlatTree(items []menu.MenuItem) []menuItemNode {
	// Build parent->children map
	childrenOf := make(map[int64][]menu.MenuItem)
	var roots []menu.MenuItem
	for _, item := range items {
		if item.ParentID == nil {
			roots = append(roots, item)
		} else {
			childrenOf[*item.ParentID] = append(childrenOf[*item.ParentID], item)
		}
	}

	var result []menuItemNode
	var walk func(items []menu.MenuItem, depth int)
	walk = func(items []menu.MenuItem, depth int) {
		for _, item := range items {
			result = append(result, menuItemNode{MenuItem: item, Depth: depth})
			if children, ok := childrenOf[item.ID]; ok {
				walk(children, depth+1)
			}
		}
	}
	walk(roots, 0)
	return result
}

// isValidLocationKey checks that a location key contains only lowercase, digits, hyphens.
func isValidLocationKey(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// menuAddress is what a menu entry of kind url stores for what was typed, and
// whether it may be stored at all.
//
// The public menu links only http, https, mailto and tel and addresses of this
// website (menu.safeLinkURL); anything else it shows as plain text. Such an
// address is refused here, where somebody can still correct it, instead of
// disappearing from the menu unnoticed. A domain typed without a scheme
// ("holzverband.example") would be a relative link to a page that does not
// exist, so it gets https:// in front. Paths, anchors, queries and a bare
// word ("kontakt") stay as they are: those are links within the website.
func menuAddress(typed string) (string, bool) {
	lower := strings.ToLower(typed)
	for _, scheme := range []string{"https://", "http://", "mailto:", "tel:"} {
		if strings.HasPrefix(lower, scheme) {
			return typed, true
		}
	}
	end := strings.IndexAny(typed, "/?#")
	if end == 0 {
		return typed, true
	}
	first := typed
	if end > 0 {
		first = typed[:end]
	}
	host, port, hasPort := strings.Cut(first, ":")
	if hasPort && !looksLikeDomain(host) {
		return "", false // a scheme: javascript:, data:, ftp: ...
	}
	if hasPort && strings.Trim(port, "0123456789") != "" {
		return "", false
	}
	if looksLikeDomain(host) {
		return "https://" + typed, true
	}
	return typed, true
}

// looksLikeDomain reports whether host reads as a domain name: labels of
// letters, digits and hyphens with a dot between them, ending in a label of
// letters only. A file name such as "impressum.html" is not one.
func looksLikeDomain(host string) bool {
	labels := strings.Split(strings.ToLower(host), ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 || strings.Trim(tld, "abcdefghijklmnopqrstuvwxyz") != "" {
		return false
	}
	switch tld {
	case "html", "htm", "php", "pdf", "xml", "txt", "jpg", "jpeg", "png", "gif", "webp", "svg", "zip":
		return false
	}
	return true
}
