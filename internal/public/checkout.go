// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

const (
	checkoutPath = "/kasse"
	thanksPath   = "/bestellung"
)

// SetOrderStore attaches the order book.
func (h *Handler) SetOrderStore(s *shop.OrderStore) { h.orders = s }

// SetOutbox attaches the outbox that carries the confirmations.
func (h *Handler) SetOutbox(o *outbox.Store) { h.outbox = o }

// HandleCheckout shows the order form and takes the order.
func (h *Handler) HandleCheckout(w http.ResponseWriter, r *http.Request) error {
	website, set, ok := h.shopRequest(w, r)
	if !ok || h.orders == nil {
		return nil
	}

	cart, err := h.carts.Get(r.Context(), website.ID, shop.TokenFrom(r))
	if err != nil {
		return err
	}
	// An empty basket has nothing to pay for; the basket page says so better
	// than an order form with no lines.
	if cart == nil || cart.Empty() {
		http.Redirect(w, r, cartPath, http.StatusSeeOther)
		return nil
	}

	audience := set.AudienceFor(r)
	values := checkoutValues{Country: "CH"}
	var errs map[string]string

	if r.Method != http.MethodPost {
		// Past the empty-basket redirect above, so a visitor without a basket
		// never gets the cookie.
		h.setCheckoutStamp(w, r, website)
	} else {
		// Bounded before it is parsed. A length declared over the bound is
		// refused unread; one that is not declared stops at the bound.
		if r.ContentLength > checkoutBodyLimit {
			return unreadableCheckout(w, r, http.StatusRequestEntityTooLarge)
		}
		r.Body = http.MaxBytesReader(w, r.Body, checkoutBodyLimit)
		if err := r.ParseForm(); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return unreadableCheckout(w, r, http.StatusRequestEntityTooLarge)
			}
			return unreadableCheckout(w, r, http.StatusBadRequest)
		}
		values = readCheckout(r)
		if !h.checkoutStampValid(r, website) {
			h.setCheckoutStamp(w, r, website)
			return h.renderCheckout(w, r, website, set, audience, cart, values, nil,
				h.themeWord(r, website, "Please check your details and send the order again."),
				http.StatusForbidden)
		}
		// Said as a notice: most of the capped fields have no place for an
		// error of their own in any shipped theme.
		if overlongField(values) != "" {
			return h.renderCheckout(w, r, website, set, audience, cart, values, nil,
				h.themeWord(r, website, "An entry is too long. Please shorten it and send the order again."),
				http.StatusOK)
		}
		// The same notice as for a missing stamp: no field has a place of its
		// own for this, and no browser sends a line break from a one-line field.
		if brokenLine(values) {
			return h.renderCheckout(w, r, website, set, audience, cart, values, nil,
				h.themeWord(r, website, "Please check your details and send the order again."),
				http.StatusOK)
		}
		errs = values.validate(audience, h.payrexxEnabled())
		if len(errs) == 0 {
			return h.placeOrder(w, r, website, set, audience, cart, values)
		}
	}

	return h.renderCheckout(w, r, website, set, audience, cart, values, errs, "", http.StatusOK)
}

// unreadableCheckout answers a body the order form cannot be read from, in the
// language of the page. There are no fields to give back.
func unreadableCheckout(w http.ResponseWriter, r *http.Request, status int) error {
	http.Error(w, i18n.T(i18n.Lang(r.Context()), "The form could not be read."), status)
	return nil
}

// checkoutValues is the order form.
type checkoutValues struct {
	Email      string
	Name       string
	Company    string
	VATNumber  string
	Phone      string
	Street     string
	PostalCode string
	City       string
	Country    string
	Note       string
	Method     string
	// Accepted records the tick on the confirmation box.
	Accepted bool
}

func readCheckout(r *http.Request) checkoutValues {
	get := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	v := checkoutValues{
		Email:      get("email"),
		Name:       get("name"),
		Company:    get("firma"),
		VATNumber:  get("uid"),
		Phone:      get("telefon"),
		Street:     get("strasse"),
		PostalCode: get("plz"),
		City:       get("ort"),
		Country:    get("land"),
		Note:       get("bemerkung"),
		Method:     get("zahlungsart"),
		Accepted:   r.FormValue("bestaetigt") != "",
	}
	if v.Country == "" {
		v.Country = "CH"
	}
	return v
}

// byField is the form's values under the names the form sends them with.
func (v checkoutValues) byField() map[string]string {
	return map[string]string{
		"email": v.Email, "name": v.Name, "firma": v.Company,
		"uid": v.VATNumber, "telefon": v.Phone,
		"strasse": v.Street, "plz": v.PostalCode,
		"ort": v.City, "land": v.Country,
		"bemerkung": v.Note, "zahlungsart": v.Method,
	}
}

// validate checks the form. online says whether the payment provider is set up;
// without it the online method is not a choice the customer can make, and a
// posted "payrexx" is a form that did not come from our page.
func (v checkoutValues) validate(audience shop.Audience, online bool) map[string]string {
	errs := map[string]string{}

	// One bare address, as the privacy search finds and erases it and as a
	// mail header takes it: the checkout is where the order's address comes
	// in, so it is the place to keep it clean.
	// ValidEmail lets through any character beyond ASCII, unseen ones too.
	if strings.ContainsFunc(v.Email, outbox.Unseen) || !dsr.ValidEmail(v.Email) {
		errs["email"] = "Bitte eine E-Mail-Adresse angeben, an die wir die Bestätigung schicken können."
	}
	if v.Name == "" {
		errs["name"] = "Bitte den Namen angeben."
	}
	if v.Street == "" {
		errs["strasse"] = "Bitte die Strasse angeben."
	}
	// Swiss postal codes are four digits. Checked as a shape rather than
	// against a list: a list would have to be maintained, and a wrong code
	// costs a delivery attempt, not a legal problem.
	if v.Country == "CH" && !isFourDigits(v.PostalCode) {
		errs["plz"] = "Eine Schweizer Postleitzahl hat vier Ziffern."
	} else if v.PostalCode == "" {
		errs["plz"] = "Bitte die Postleitzahl angeben."
	}
	if v.City == "" {
		errs["ort"] = "Bitte den Ort angeben."
	}
	if audience == shop.Business && v.Company == "" {
		errs["firma"] = "Bitte den Firmennamen angeben."
	}
	switch {
	case v.Method == shop.PayInvoice, v.Method == shop.PayPrepay:
	case v.Method == shop.PayPayrexx && online:
	default:
		errs["zahlungsart"] = "Bitte eine Zahlungsart wählen."
	}
	// The Button solution: the customer confirms that this order costs money.
	// Not required by Swiss law the way it is in the EU, but the moment of
	// consent is worth having recorded either way.
	if !v.Accepted {
		errs["bestaetigt"] = "Bitte bestätigen Sie die kostenpflichtige Bestellung."
	}
	return errs
}

func isFourDigits(s string) bool {
	if len(s) != 4 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// checkoutRetryAfter is what an order refused for a limit, on the confirmations
// or on the network's orders, is told to wait.
const checkoutRetryAfter = time.Hour

// placeOrder writes the order and sends the customer to the confirmation.
func (h *Handler) placeOrder(w http.ResponseWriter, r *http.Request, website *domain.Website,
	set shop.Settings, audience shop.Audience, cart *shop.Cart, values checkoutValues) error {

	// The network's budget is reserved inside the order's transaction and not
	// before it: only there is it known that this submit would place an order.
	// The write transaction lets one of the two clicks on one basket through
	// first, and the second finds the basket empty before any hook runs, so it
	// is never refused for a budget the first one used up. An order that fails,
	// here or later, gives the reservation back. The hook runs first and makes
	// no database call.
	var reserved *auth.Attempt
	defer func() {
		if reserved != nil {
			reserved.Refund() // nothing, after Fail
		}
	}()
	hooks := []shop.OrderHook{func(context.Context, *sql.Tx, *shop.Order) error {
		attempt, ok := h.reserveCheckout(r)
		if !ok {
			return errNetworkBudget
		}
		reserved = attempt
		return nil
	}}

	// The confirmation and the operator's notification are written now and sent
	// by the background run. They are queued through the order's own
	// transaction: they commit with the order or not at all, and the limits on
	// confirmations are counted where no second order can slip in between. A
	// refusal for a limit refuses the order, on purpose.
	if h.outbox != nil {
		// Built before Place: the site's address may be read from the database,
		// which nothing inside the transaction may do.
		shopInfo := outboxShop(h.canonicalBase(r, website), website)
		shopInfo.Lang = i18n.Lang(r.Context()) // the page's language
		hooks = append(hooks, func(ctx context.Context, tx *sql.Tx, order *shop.Order) error {
			return h.outbox.QueueOrder(ctx, tx, outbox.ForOrder(shopInfo, order))
		})
	}

	order, err := h.orders.Place(r.Context(), website.ID, set, audience, cart, shop.Customer{
		Email: values.Email, Name: values.Name, Company: values.Company,
		VATNumber: values.VATNumber, Phone: values.Phone,
		Street: values.Street, PostalCode: values.PostalCode,
		City: values.City, Country: values.Country, Note: values.Note,
	}, values.Method, hooks...)

	if err != nil {
		// Nothing left to order inside the order's own transaction. Usually the
		// second of two submits of one basket, whose order the first has already
		// placed and confirmed by mail. It is answered like a checkout without a
		// basket and writes no cookie, so it undoes nothing the first one did.
		if errors.Is(err, shop.ErrCartEmpty) {
			http.Redirect(w, r, cartPath, http.StatusSeeOther)
			return nil
		}
		if limit := refusingLimit(err); limit != "" {
			// The limit's name and never the address. The visitor is told
			// neither: all the limits answer alike, so the answer does not say
			// whether an address has ordered before.
			slog.Warn("order refused: a limit is reached",
				"website", website.ID, "limit", limit)
			web.RetryAfter(w, checkoutRetryAfter)
			return h.renderCheckout(w, r, website, set, audience, cart, values, nil,
				h.themeWord(r, website, "Your order cannot be taken just now. Please try again later or contact the shop."),
				http.StatusTooManyRequests)
		}
		var soldOut shop.ErrOutOfStock
		if ok := asOutOfStock(err, &soldOut); ok {
			// Back to the form with the reason, not a bare error page: the
			// basket is still there and one line has to change. The sentence
			// comes from the theme's catalogue in the page's language.
			return h.renderCheckout(w, r, website, set, audience, cart, values, nil,
				h.themeWordf(r, website, "%s is no longer available in the quantity needed. Please adjust your cart.", soldOut.Title),
				http.StatusOK)
		}
		return fmt.Errorf("place order: %w", err)
	}
	if reserved != nil {
		reserved.Fail() // the order is written: it counts
	}

	// The basket is gone; keeping the cookie would show an empty one forever.
	// The stamp has done its work with it.
	shop.ClearCartCookie(w, h.secure)
	h.clearCheckoutStamp(w, r, website)

	// Online payment goes to the provider instead of straight to the
	// confirmation. The order already exists, so a customer who abandons the
	// payment page still leaves a record behind rather than nothing.
	if values.Method == shop.PayPayrexx && h.payrexxEnabled() {
		return h.startPayment(w, r, website, order)
	}

	// Redirect rather than render, so a reload does not look like a second
	// order — and the number is in the address, which is what people bookmark.
	http.Redirect(w, r, thanksPath+"/"+order.Token, http.StatusSeeOther)
	return nil
}

// refusingLimit names the limit that refused an order, on the confirmations or
// on the network's orders, or "" when err is something else.
func refusingLimit(err error) string {
	switch {
	case errors.Is(err, errNetworkBudget):
		return "network"
	case errors.Is(err, outbox.ErrRecipientLimit):
		return "recipient"
	case errors.Is(err, outbox.ErrWebsiteLimit):
		return "website"
	}
	return ""
}

// themeWord is one of the theme's words the program mints itself, in the
// language of the page being served.
func (h *Handler) themeWord(r *http.Request, website *domain.Website, key string) string {
	tag := LocaleFrom(r.Context())
	if tag == "" {
		tag = website.Locale
	}
	return h.loader.Word(r.Context(), website.ID, tag, key)
}

// themeWordf is themeWord for a sentence with a value in it: the frame is
// translated first and filled after, as the themes' tf does it. A value is an
// argument and never part of the format.
func (h *Handler) themeWordf(r *http.Request, website *domain.Website, key string, args ...any) string {
	return fmt.Sprintf(h.themeWord(r, website, key), args...)
}

// outboxShop is the website as a message needs to see it.
func outboxShop(base string, w *domain.Website) outbox.Shop {
	return outbox.Shop{
		Name:           w.Name,
		URL:            base,
		OrderEmail:     w.OrderEmail,
		PaymentDetails: w.PaymentDetails,
		VATNumber:      w.VATNumber,
		Currency:       money.CurrencyFor(w.Currency),
	}
}

func asOutOfStock(err error, target *shop.ErrOutOfStock) bool {
	if e, ok := err.(shop.ErrOutOfStock); ok {
		*target = e
		return true
	}
	return false
}

// renderCheckout draws the order form, answered with status once the page has
// rendered.
func (h *Handler) renderCheckout(w http.ResponseWriter, r *http.Request, website *domain.Website,
	set shop.Settings, audience shop.Audience, cart *shop.Cart,
	values checkoutValues, errs map[string]string, notice string, status int) error {

	totals := cart.Total(set, audience)

	data := tmpl.PageData{
		Site:  h.siteData(r, website),
		Page:  tmpl.PageContent{Title: "Kasse", Slug: "kasse"},
		Menus: h.loadMenus(r, website.ID),
		Shop:  h.shopData(r, website),
		Cart:  h.cartView(r.Context(), website, set, audience, cart, totals),
		Checkout: tmpl.CheckoutData{
			Action:       h.localePath(r, website, checkoutPath),
			Errors:       errs,
			Notice:       notice,
			Business:     audience == shop.Business,
			ReturnPolicy: set.ReturnPolicy,
			Methods:      h.paymentMethods(),
			Values:       values.byField(),
			Accepted:     values.Accepted,
		},
	}
	snippets := h.loadSnippets(r, website.ID)
	h.fillSnippets(r, &data.Site, website.ID, snippets)
	data.Meta = metaData(data.Site, nil, checkoutPath)
	data.Meta.NoIndex = true

	content, err := h.loader.RenderPage(r.Context(), website.ID, "checkout.html", data)
	if err != nil {
		return fmt.Errorf("render checkout: %w", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err = w.Write(content)
	return err
}

// paymentMethods lists what the customer may choose.
//
// Online payment comes first when it is available: it is the one that finishes
// the order there and then, and the two others leave the operator waiting.
func (h *Handler) paymentMethods() []tmpl.PaymentMethod {
	var methods []tmpl.PaymentMethod
	if h.payrexxEnabled() {
		methods = append(methods, tmpl.PaymentMethod{
			Value: shop.PayPayrexx,
			Label: "Online bezahlen",
			// The methods actually offered are whatever the operator has
			// switched on in their Payrexx account, so this names the usual
			// ones without promising any single one of them.
			Note: "TWINT, Karte oder PostFinance — Sie werden zur Zahlung weitergeleitet.",
		})
	}
	return append(methods,
		tmpl.PaymentMethod{Value: shop.PayInvoice, Label: "Rechnung",
			Note: "Sie erhalten die Rechnung mit der Ware."},
		tmpl.PaymentMethod{Value: shop.PayPrepay, Label: "Vorauskasse",
			Note: "Wir liefern, sobald der Betrag eingetroffen ist."},
	)
}

// HandleOrderConfirmation shows a placed order.
//
// Reachable by a private token alone, with no login. The token is 128 random
// bits, so the page cannot be found by counting; the order number is shown on
// it but opens nothing. It shows what was ordered and where it goes, which the
// person who placed it already knows — and no payment details, because there
// are none to show.
func (h *Handler) HandleOrderConfirmation(w http.ResponseWriter, r *http.Request) error {
	website, set, ok := h.shopRequest(w, r)
	if !ok || h.orders == nil {
		return nil
	}

	order, err := h.orders.ByToken(r.Context(), website.ID, r.PathValue("token"))
	if err != nil {
		return err
	}
	if order == nil {
		return h.serve404(w, r, website)
	}

	data := tmpl.PageData{
		Site:  h.siteData(r, website),
		Page:  tmpl.PageContent{Title: "Bestellung " + order.Number, Slug: "bestellung"},
		Menus: h.loadMenus(r, website.ID),
		Shop:  h.shopData(r, website),
		Order: orderView(set, order),
	}
	snippets := h.loadSnippets(r, website.ID)
	h.fillSnippets(r, &data.Site, website.ID, snippets)
	data.Meta = metaData(data.Site, nil, thanksPath+"/"+order.Token)
	data.Meta.NoIndex = true

	content, err := h.loader.RenderPage(r.Context(), website.ID, "order.html", data)
	if err != nil {
		return fmt.Errorf("render order: %w", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err = w.Write(content)
	return err
}

// orderView maps an order onto what a template renders.
func orderView(set shop.Settings, o *shop.Order) tmpl.OrderData {
	c := set.Currency
	if o.Currency != "" {
		c = currencyOf(o.Currency)
	}

	view := tmpl.OrderData{
		Number:  o.Number,
		Email:   o.Customer.Email,
		Name:    o.Customer.Name,
		Company: o.Customer.Company,
		Address: strings.TrimSpace(o.Customer.Street + ", " +
			o.Customer.PostalCode + " " + o.Customer.City + ", " + o.Customer.Country),
		Note:           o.Customer.Note,
		Status:         o.Status,
		PaymentLabel:   paymentLabel(o.PaymentMethod),
		PaymentNote:    paymentNote(o),
		PaymentPending: o.PaymentStatus == shop.PaymentOpen || o.PaymentStatus == shop.PaymentFailed,
		ReturnPolicy:   o.ReturnPolicy,
		Totals: tmpl.CartTotals{
			Items:        c.Format(o.Totals.ItemsGross),
			Shipping:     c.Format(o.Totals.ShippingGross),
			ShippingFree: o.Totals.ShippingGross == 0,
			Total:        c.Format(o.Totals.TotalGross),
		},
	}
	if o.VATExempt {
		view.Totals.TaxNote = "keine MWST (Kleinunternehmen)"
	} else if o.Totals.TotalTax > 0 {
		view.Totals.TaxLines = []tmpl.CartTaxLine{{
			Label: "MWST",
			Net:   c.Format(o.Totals.TotalNet),
			Tax:   c.Format(o.Totals.TotalTax),
		}}
	}

	for _, it := range o.Items {
		view.Lines = append(view.Lines, tmpl.CartLine{
			Title:     it.Title,
			Subtitle:  it.Subtitle,
			Quantity:  it.Quantity,
			UnitPrice: c.Format(it.UnitGross),
			LinePrice: c.Format(it.LineGross),
			Available: true,
		})
	}
	return view
}

// currencyOf resolves a stored currency code.
//
// An order carries its own code: a shop that switches currency later must not
// reprint an old order in the new one.
func currencyOf(code string) money.Currency { return money.CurrencyFor(code) }

// paymentNote tells the customer where their payment stands.
//
// Written for the person who just pressed the button and wants to know whether
// they still owe something. "Offen" on its own would not answer that — with
// online payment it means the payment did not go through and they should try
// again, with an invoice it means nothing is expected of them yet.
func paymentNote(o *shop.Order) string {
	// A cancelled order waits for no money and goes into no work.
	if o.Status == shop.OrderCancelled && o.PaymentStatus != shop.PaymentRefunded {
		if o.PaymentStatus == shop.PaymentPaid {
			return "Diese Bestellung wurde storniert. Die Zahlung ist eingegangen, wir melden uns bei Ihnen."
		}
		return "Diese Bestellung wurde storniert."
	}
	switch o.PaymentMethod {
	case shop.PayPayrexx:
		switch o.PaymentStatus {
		case shop.PaymentPaid:
			return "Die Zahlung ist eingegangen. Vielen Dank."
		case shop.PaymentFailed:
			return "Die Zahlung wurde nicht abgeschlossen. Melden Sie sich bei uns, dann finden wir einen anderen Weg."
		case shop.PaymentRefunded:
			return "Der Betrag wurde zurückerstattet."
		default:
			return "Die Zahlung ist noch nicht bestätigt. Sobald sie eintrifft, geht die Bestellung in Arbeit."
		}
	case shop.PayPrepay:
		if o.PaymentStatus == shop.PaymentPaid {
			return "Die Zahlung ist eingegangen. Vielen Dank."
		}
		return "Wir schicken Ihnen die Zahlungsangaben per E-Mail und liefern, sobald der Betrag eingetroffen ist."
	default:
		if o.PaymentStatus == shop.PaymentPaid {
			return "Die Rechnung ist beglichen. Vielen Dank."
		}
		return "Die Rechnung liegt der Sendung bei."
	}
}

func paymentLabel(method string) string {
	switch method {
	case shop.PayPrepay:
		return "Vorauskasse"
	case shop.PayPayrexx:
		return "Online-Zahlung"
	default:
		return "Rechnung"
	}
}
