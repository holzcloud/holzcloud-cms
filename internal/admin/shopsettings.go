// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// shopSettingsValues is the shop configuration as the form carries it.
type shopSettingsValues struct {
	// SettingsInput is the typed text, shared with OpSaveShopSettings so the
	// assistant's tool is held to the same validation as this form.
	shop.SettingsInput

	shipping money.Amount
	freeAt   *money.Amount
}

// shopSettingsData backs the settings screen.
type shopSettingsData struct {
	web.LayoutData
	web.FormState
	Values shopSettingsValues
	Rates  []struct {
		Value int
		Label string
	}
}

func (v *shopSettingsValues) validate(errs web.FormErrors) {
	// The form trims these as it reads them; an assistant's tool call does
	// not, so the same tidying happens here once for both.
	v.Currency = strings.ToUpper(strings.TrimSpace(v.Currency))
	v.VATNumber = strings.TrimSpace(v.VATNumber)
	v.ReturnPolicy = strings.TrimSpace(v.ReturnPolicy)
	v.OrderEmail = strings.TrimSpace(v.OrderEmail)
	v.PaymentDetails = strings.TrimSpace(v.PaymentDetails)

	// The path is a single segment, like blog_base. A slash here would produce
	// routes nobody can reach.
	v.ShopBase = strings.Trim(strings.TrimSpace(v.ShopBase), "/")
	if strings.ContainsAny(v.ShopBase, "/ ?#") {
		errs.Add("shop_base", "Just one path segment, without a slash — for example: shop")
	}

	if amount, err := money.ParseAmount(v.ShippingGross); err != nil || amount < 0 {
		errs.Add("shipping", "Amount not readable.")
	} else {
		v.shipping = amount
	}

	// Empty means there is no free-shipping threshold at all. Zero would mean
	// "free from nothing", which is a promise of always free — a different
	// offer, and one an operator should have to type on purpose.
	if text := strings.TrimSpace(v.ShippingFreeAt); text != "" {
		amount, err := money.ParseAmount(text)
		if err != nil || amount < 0 {
			errs.Add("free_from", "Amount not readable.")
		} else {
			v.freeAt = &amount
		}
	}

	if !money.KnownRate(money.TaxRate(v.ShippingTaxBP)) {
		errs.Add("shipping_tax", "Please choose one of the Swiss tax rates.")
	}

	// Empty is allowed and means: no notice goes out. An address without an @,
	// on the other hand, is a typo, and that would otherwise come to light only
	// with the first order nobody notices.
	if v.OrderEmail != "" && !strings.Contains(v.OrderEmail, "@") {
		errs.Add("order_email", "That does not look like an email address.")
	}

	switch v.PriceDisplay {
	case shop.DisplayPrivate, shop.DisplayBusiness, shop.DisplayBoth:
	default:
		v.PriceDisplay = shop.DisplayPrivate
	}
	if v.Currency == "" {
		v.Currency = "CHF"
	}
}

// HandleShopSettings shows and stores a website's shop configuration.
func (h *Handler) HandleShopSettings(w http.ResponseWriter, r *http.Request) error {
	ws, ok, err := h.shopWebsite(w, r)
	if err != nil || !ok {
		return err
	}

	if r.Method == http.MethodPost {
		return h.handleShopSettingsSave(w, r, ws)
	}

	values := shopSettingsValuesOf(ws)
	return h.renderShopSettings(w, r, ws, values, web.NewFormState())
}

// shopSettingsValuesOf is a website's stored shop configuration as the form
// shows it.
func shopSettingsValuesOf(ws *domain.Website) shopSettingsValues {
	values := shopSettingsValues{SettingsInput: shop.SettingsInput{
		ShopBase:       ws.ShopBase,
		Currency:       ws.Currency,
		ShippingGross:  money.Input(money.Amount(ws.ShippingGross)),
		ShippingTaxBP:  ws.ShippingTaxBP,
		PriceDisplay:   ws.PriceDisplay,
		VATExempt:      ws.VATExempt,
		VATNumber:      ws.VATNumber,
		ReturnPolicy:   ws.ReturnPolicy,
		OrderEmail:     ws.OrderEmail,
		PaymentDetails: ws.PaymentDetails,
	}}
	if ws.ShippingFreeFrom != nil {
		values.ShippingFreeAt = money.Input(money.Amount(*ws.ShippingFreeFrom))
	}
	return values
}

func (h *Handler) renderShopSettings(w http.ResponseWriter, r *http.Request,
	ws *domain.Website, values shopSettingsValues, state web.FormState) error {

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

	data := shopSettingsData{
		LayoutData: web.NewLayoutData(r, h.sm, "Shop – "+ws.Name),
		FormState:  state,
		Values:     values,
		Rates:      rates,
	}
	data.ActiveNav = "shop-settings"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "shop_settings", data)
}

func (h *Handler) handleShopSettingsSave(w http.ResponseWriter, r *http.Request, ws *domain.Website) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	values := shopSettingsValues{SettingsInput: shop.SettingsInput{
		ShopBase:       r.FormValue("shop_base"),
		Currency:       strings.ToUpper(strings.TrimSpace(r.FormValue("currency"))),
		ShippingGross:  r.FormValue("shipping_gross"),
		ShippingFreeAt: r.FormValue("shipping_free_from"),
		PriceDisplay:   r.FormValue("price_display"),
		VATExempt:      r.FormValue("vat_exempt") != "",
		VATNumber:      strings.TrimSpace(r.FormValue("vat_number")),
		ReturnPolicy:   strings.TrimSpace(r.FormValue("return_policy")),
		OrderEmail:     strings.TrimSpace(r.FormValue("order_email")),
		PaymentDetails: strings.TrimSpace(r.FormValue("payment_details")),
	}}
	values.ShippingTaxBP, _ = strconv.Atoi(r.FormValue("shipping_tax_bp"))

	state := web.NewFormState()
	if err := h.saveShopSettings(r.Context(), ws.ID, &values, state.Errors); err != nil {
		return err
	}
	if state.Errors.Any() {
		return h.renderShopSettings(w, r, ws, values, state)
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Shop settings saved")
	return h.redirect(w, r, "/admin/websites/"+strconv.FormatInt(ws.ID, 10)+"/shop")
}

// saveShopSettings validates and stores a website's shop configuration. The
// form and OpSaveShopSettings both come through here. A problem with what was
// typed lands in errs and stores nothing.
func (h *Handler) saveShopSettings(ctx context.Context, websiteID int64, values *shopSettingsValues, errs web.FormErrors) error {
	values.validate(errs)
	if errs.Any() {
		return nil
	}

	var freeFrom any
	if values.freeAt != nil {
		freeFrom = int64(*values.freeAt)
	}
	exempt := 0
	if values.VATExempt {
		exempt = 1
	}

	if _, err := h.db.Write.ExecContext(ctx,
		`UPDATE websites SET shop_base=$1, currency=$2, shipping_gross=$3,
		 shipping_free_from=$4, shipping_tax_bp=$5, price_display=$6,
		 vat_exempt=$7, vat_number=$8, return_policy=$9,
		 order_email=$10, payment_details=$11 WHERE id=$12`,
		values.ShopBase, values.Currency, int64(values.shipping), freeFrom,
		values.ShippingTaxBP, values.PriceDisplay, exempt, values.VATNumber,
		values.ReturnPolicy, values.OrderEmail, values.PaymentDetails, websiteID); err != nil {
		return err
	}

	// The resolver caches the whole website row and the loader caches the
	// parsed theme. Without both, a changed shop path stays invisible until a
	// restart — the same trap the design tokens fell into.
	h.invalidateWebsiteCaches(websiteID)
	return nil
}
