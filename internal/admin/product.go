// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// SetProductStore attaches the catalogue. Nil leaves every shop screen 404ing,
// which is what a build without a shop should do.
func (h *Handler) SetProductStore(s *shop.Store) { h.products = s }

// productValues is one product as the form carries it.
//
// Prices travel as the text the operator typed, not as a number: rejecting
// "49,50" because the field is an int would be the CMS being pedantic about a
// notation people use every day. The parsing happens once, in validate.
type productValues struct {
	// ProductInput is the typed text. It is shared with OpSaveProduct, so the
	// assistant's tools and this form are validated by the same code below.
	shop.ProductInput

	// parsed results, filled by validate
	price money.Amount
	stock *int
}

// productListData backs the product list screen.
type productListData struct {
	web.LayoutData
	web.FormState
	Products []*shop.Product
	Currency money.Currency
	ShopBase string
	// SiteBase is the website's address, scheme and domain, "" without a
	// domain; the View link needs it because the admin may live on a host of
	// its own.
	SiteBase string
	// MayPublish decides, per row, whether Delete is offered: somebody
	// without the publishing right deletes drafts and not published
	// products, as page_row.html does for pages.
	MayPublish bool
}

// productFormData backs the create/edit screen.
type productFormData struct {
	web.LayoutData
	web.FormState
	Values productValues
	IsEdit bool
	Media  []media.Media
	Rates  []struct {
		Value int
		Label string
	}
	Website *domain.Website
	// MayPublish offers the status choice. Without it the form says instead
	// that the product stays a draft, because handleProductSave stores
	// nothing else for such a person.
	MayPublish bool
	// Locked is a published product opened by somebody without the
	// publishing right: its values stand in a disabled fieldset under the
	// read-only notice, and there is no Save.
	Locked bool
}

func (v *productValues) validate(errs web.FormErrors) {
	v.Title = strings.TrimSpace(v.Title)
	v.Slug = strings.TrimSpace(v.Slug)
	// The form trims these as it reads them; an assistant's tool call does
	// not, so the same tidying happens here once for both.
	v.Subtitle = strings.TrimSpace(v.Subtitle)
	v.SKU = strings.TrimSpace(v.SKU)
	v.DeliveryNote = strings.TrimSpace(v.DeliveryNote)

	if v.Title == "" {
		errs.Add("title", "Please give a title.")
	}
	if v.Slug == "" {
		v.Slug = slugify(v.Title)
	}
	if v.Slug == "" {
		errs.Add("slug", "The address must contain letters or digits.")
	}

	amount, err := money.ParseAmount(v.Price)
	if err != nil {
		errs.Add("price", "Price not readable. Examples: 49.50, 1'234.00")
	} else if amount < 0 {
		errs.Add("price", "A price cannot be negative.")
	} else {
		v.price = amount
	}

	if !money.KnownRate(money.TaxRate(v.TaxBP)) {
		errs.Add("tax", "Please choose one of the Swiss tax rates.")
	}

	// Empty is "not tracked", which is a different thing from zero. A joiner
	// who builds to order has no stock level, and forcing a number here would
	// mark every made-to-measure piece as sold out.
	switch text := strings.TrimSpace(v.StockText); text {
	case "":
		v.stock = nil
	default:
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 {
			errs.Add("stock", "Please give a number from 0 upwards, or leave the field empty.")
		} else {
			v.stock = &n
		}
	}

	if v.Status != shop.StatusDraft && v.Status != shop.StatusPublished {
		v.Status = shop.StatusDraft
	}
}

// HandleProductList shows a website's catalogue.
func (h *Handler) HandleProductList(w http.ResponseWriter, r *http.Request) error {
	ws, ok, err := h.shopWebsite(w, r)
	if err != nil || !ok {
		return err
	}

	products, err := h.products.List(r.Context(), ws.ID)
	if err != nil {
		return err
	}

	data := productListData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Products – %s", ws.Name)),
		FormState:  web.NewFormState(),
		Products:   products,
		Currency:   money.CurrencyFor(ws.Currency),
		ShopBase:   ws.ShopBase,
		SiteBase:   h.siteBase(r, ws.ID),
		MayPublish: h.mayPublish(r),
	}
	data.ActiveNav = "products"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "product_list", data)
}

// HandleProductForm creates and edits one product.
func (h *Handler) HandleProductForm(w http.ResponseWriter, r *http.Request) error {
	ws, ok, err := h.shopWebsite(w, r)
	if err != nil || !ok {
		return err
	}

	if r.Method == http.MethodPost {
		return h.handleProductSave(w, r, ws)
	}

	values := productValues{ProductInput: shop.ProductInput{
		Status: shop.StatusDraft,
		TaxBP:  int(money.RateStandard),
		Price:  "0.00",
	}}
	isEdit := false

	if raw := r.PathValue("productID"); raw != "" && raw != "neu" {
		id, _ := strconv.ParseInt(raw, 10, 64)
		p, err := h.products.Get(r.Context(), id)
		if err != nil {
			return err
		}
		if p == nil || p.WebsiteID != ws.ID {
			http.NotFound(w, r)
			return nil
		}
		values = productToValues(p)
		values.Terms = h.productTermNames(r.Context(), ws.ID, p.ID)
		isEdit = true
	}

	return h.renderProductForm(w, r, ws, values, isEdit, h.mayPublish(r), web.NewFormState())
}

func (h *Handler) renderProductForm(w http.ResponseWriter, r *http.Request,
	ws *domain.Website, values productValues, isEdit, mayPublish bool, state web.FormState) error {

	// Only images: a PDF cannot be a product picture, and offering one in the
	// dropdown is an invitation to a broken page.
	items, _, err := h.mediaStore.List(r.Context(), ws.ID,
		media.Filter{MimePrefix: "image/"}, 1, 500)
	if err != nil {
		return err
	}

	rates := make([]struct {
		Value int
		Label string
	}, 0, len(money.SwissRates))
	for _, r := range money.SwissRates {
		rates = append(rates, struct {
			Value int
			Label string
		}{int(r.Rate), r.Label})
	}

	title := web.T(r, "New product")
	if isEdit {
		title = web.T(r, "Edit product")
	}
	data := productFormData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "%s – %s", title, ws.Name)),
		FormState:  state,
		Values:     values,
		IsEdit:     isEdit,
		Media:      items,
		Rates:      rates,
		Website:    ws,
		MayPublish: mayPublish,
	}
	// The screen answers with the doors' own predicate and the request's one
	// answer, so the two cannot disagree. On a GET values.Status is the stored
	// status; a POST that would change a published product is refused before
	// it could reach this re-render.
	data.Locked = isEdit && productLockedFor(mayPublish, &shop.Product{ID: values.ID, Status: values.Status})
	data.ActiveNav = "products"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "product_form", data)
}

func (h *Handler) handleProductSave(w http.ResponseWriter, r *http.Request, ws *domain.Website) error {
	// The page rule, for products. Somebody without the publishing
	// right may not touch a published product. Asked here, before
	// saveProduct, so neither the product nor its categories are written —
	// and not in saveProduct, which OpSaveProduct shares.
	mayPublish := h.mayPublish(r)
	if raw := r.PathValue("productID"); !mayPublish && raw != "" && raw != "neu" {
		id, _ := strconv.ParseInt(raw, 10, 64)
		p, err := h.products.Get(r.Context(), id)
		if err != nil {
			return err
		}
		if p == nil || p.WebsiteID != ws.ID {
			http.NotFound(w, r)
			return nil
		}
		if productLockedFor(mayPublish, p) {
			web.SetFlashError(h.sm, r.Context(), readOnlySentence())
			return h.redirect(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/produkte/"+strconv.FormatInt(p.ID, 10))
		}
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	values := productValues{ProductInput: shop.ProductInput{
		Title:        r.FormValue("title"),
		Slug:         r.FormValue("slug"),
		Subtitle:     strings.TrimSpace(r.FormValue("subtitle")),
		Markdown:     r.FormValue("description_markdown"),
		SKU:          strings.TrimSpace(r.FormValue("sku")),
		Price:        r.FormValue("price"),
		StockText:    r.FormValue("stock"),
		DeliveryNote: strings.TrimSpace(r.FormValue("delivery_note")),
		Status:       r.FormValue("status"),
		Terms:        r.FormValue("terms"),
	}}
	values.TaxBP, _ = strconv.Atoi(r.FormValue("tax_bp"))
	values.WeightGrams, _ = strconv.Atoi(r.FormValue("weight_grams"))
	values.FeaturedID, _ = strconv.ParseInt(r.FormValue("featured_media_id"), 10, 64)
	if raw := r.PathValue("productID"); raw != "" && raw != "neu" {
		values.ID, _ = strconv.ParseInt(raw, 10, 64)
	}
	// Whatever status was posted, what such a person saves is a draft — the
	// counterpart of handlePageCreatePost and handlePageEditPost. Without
	// this a posted status=published put a new product or a draft online.
	if !mayPublish {
		values.Status = shop.StatusDraft
	}

	state := web.NewFormState()
	_, err := h.saveProduct(r.Context(), ws.ID, &values, state.Errors)
	if state.Errors.Any() {
		return h.renderProductForm(w, r, ws, values, values.ID != 0, mayPublish, state)
	}
	// The address named this website and the product id named another one. The
	// same answer the edit screen already gives for the same disagreement.
	if errors.Is(err, shop.ErrNotFound) {
		http.NotFound(w, r)
		return nil
	}
	if err != nil {
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Product saved")
	return h.redirect(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/produkte")
}

// saveProduct validates and stores one product, creating it when values.ID is
// zero. The form and OpSaveProduct both come through here. A problem with what
// was typed lands in errs and stores nothing; err is for everything else, and
// shop.ErrNotFound means the product id belongs to another website.
func (h *Handler) saveProduct(ctx context.Context, websiteID int64, values *productValues, errs web.FormErrors) (int64, error) {
	values.validate(errs)
	// The picture is an id from the form or the tool call, so it is held against
	// the website before it is stored, as a page's blocks are (checkBlockMedia).
	// The lookup knows films too; a product picture is none.
	if values.FeaturedID > 0 {
		if img, ok := h.blockImages(ctx, websiteID)(values.FeaturedID); !ok || img.Film {
			errs.Add("featured_media_id", "Please choose a picture of this website.")
		}
	}
	if errs.Any() {
		return 0, nil
	}

	// The description goes through the same markdown-then-sanitise pipeline as
	// a page. Anything else would make the product the one place where an
	// editor's HTML reaches a visitor unchecked.
	html, err := page.RenderMarkdown(values.Markdown)
	if err != nil {
		return 0, err
	}

	// The excerpt keeps a value marker, as a page's does: the shop resolves
	// values in a product's description and in its summary at delivery
	// (internal/public/shop.go), so a changed value reaches the catalogue
	// without saving the product.
	p := &shop.Product{
		ID:                  values.ID,
		WebsiteID:           websiteID,
		Slug:                values.Slug,
		Title:               values.Title,
		Subtitle:            values.Subtitle,
		DescriptionMarkdown: values.Markdown,
		DescriptionHTML:     html,
		Excerpt:             page.Excerpt(values.Markdown),
		SKU:                 values.SKU,
		PriceGross:          values.price,
		TaxRate:             money.TaxRate(values.TaxBP),
		Stock:               values.stock,
		WeightGrams:         values.WeightGrams,
		DeliveryNote:        values.DeliveryNote,
		Status:              values.Status,
	}
	if values.FeaturedID > 0 {
		p.FeaturedMediaID = &values.FeaturedID
	}

	var saveErr error
	if p.ID == 0 {
		p.ID, saveErr = h.products.Create(ctx, p)
	} else {
		// websiteID rather than p.WebsiteID read back from anywhere: the store
		// has to be told which website was authorised, not which one the
		// request claims to be about.
		saveErr = h.products.Update(ctx, websiteID, p)
	}
	if saveErr == shop.ErrSlugTaken {
		errs.Add("slug", "That address is already taken.")
		return 0, nil
	}
	// A foreign product (shop.ErrNotFound) returns here, before
	// setProductTerms, so it keeps its categories as well as its price.
	if saveErr != nil {
		return 0, saveErr
	}

	if err := h.setProductTerms(ctx, websiteID, p.ID, values.Terms); err != nil {
		return p.ID, err
	}
	return p.ID, nil
}

// HandleProductDelete removes a product.
func (h *Handler) HandleProductDelete(w http.ResponseWriter, r *http.Request) error {
	ws, ok, err := h.shopWebsite(w, r)
	if err != nil || !ok {
		return err
	}
	id, err := strconv.ParseInt(r.PathValue("productID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	// Scoped twice over: the check below answers 404 with the wording the rest
	// of the admin uses, and the store refuses the same request on its own so
	// that a caller who forgets deletes nothing rather than something.
	p, err := h.products.Get(r.Context(), id)
	if err != nil {
		return err
	}
	if p == nil || p.WebsiteID != ws.ID {
		http.NotFound(w, r)
		return nil
	}
	// A published product is a publisher's to remove; a draft is deleted as
	// a draft page is moved to the wastebasket.
	if productLockedFor(h.mayPublish(r), p) {
		web.SetFlashError(h.sm, r.Context(), readOnlySentence())
		return h.redirect(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/produkte")
	}
	if err := h.products.Delete(r.Context(), ws.ID, id); err != nil {
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Product deleted")
	return h.redirect(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/produkte")
}

// shopWebsite resolves the website from the path and reports whether the
// request may continue.
func (h *Handler) shopWebsite(w http.ResponseWriter, r *http.Request) (*domain.Website, bool, error) {
	if h.products == nil {
		http.NotFound(w, r)
		return nil, false, nil
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil, false, nil
	}
	ws, err := h.domains.GetWebsite(r.Context(), id)
	if err != nil {
		return nil, false, err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil, false, nil
	}
	return ws, true, nil
}

func productToValues(p *shop.Product) productValues {
	v := productValues{ProductInput: shop.ProductInput{
		ID:           p.ID,
		Slug:         p.Slug,
		Title:        p.Title,
		Subtitle:     p.Subtitle,
		Markdown:     p.DescriptionMarkdown,
		SKU:          p.SKU,
		Price:        money.Input(p.PriceGross),
		TaxBP:        int(p.TaxRate),
		WeightGrams:  p.WeightGrams,
		DeliveryNote: p.DeliveryNote,
		Status:       p.Status,
	}}
	if p.Stock != nil {
		v.StockText = strconv.Itoa(*p.Stock)
	}
	if p.FeaturedMediaID != nil {
		v.FeaturedID = *p.FeaturedMediaID
	}
	return v
}

// productTermNames renders a product's categories as the comma-separated text
// the form edits — the same shape the page editor uses for labels.
func (h *Handler) productTermNames(ctx context.Context, websiteID, productID int64) string {
	if h.terms == nil {
		return ""
	}
	ids, err := h.products.TermIDs(ctx, productID)
	if err != nil || len(ids) == 0 {
		return ""
	}
	all, err := h.terms.ListAll(ctx, websiteID)
	if err != nil {
		return ""
	}
	wanted := make(map[int64]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var names []string
	for _, t := range all {
		if wanted[t.ID] {
			names = append(names, t.Name)
		}
	}
	return strings.Join(names, ", ")
}

// setProductTerms turns the typed names into label rows, creating the ones that
// do not exist yet — the same behaviour the page editor has, so a shop and a
// blog share one vocabulary instead of drifting into two.
func (h *Handler) setProductTerms(ctx context.Context, websiteID, productID int64, raw string) error {
	if h.terms == nil {
		return nil
	}
	var names []string
	for _, part := range strings.Split(raw, ",") {
		if name := strings.TrimSpace(part); name != "" {
			names = append(names, name)
		}
	}

	return h.terms.SetForProduct(ctx, websiteID, productID, names)
}
