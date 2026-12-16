// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/money"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Order status values.
const (
	OrderNew       = "new"
	OrderPaid      = "paid"
	OrderShipped   = "shipped"
	OrderCancelled = "cancelled"
)

// Payment methods and states.
const (
	PayInvoice = "invoice"
	PayPrepay  = "prepay"
	PayPayrexx = "payrexx"

	PaymentOpen     = "open"
	PaymentPaid     = "paid"
	PaymentFailed   = "failed"
	PaymentRefunded = "refunded"
)

// ErrOutOfStock is returned when the basket can no longer be fulfilled.
//
// It names the article, because "something in your basket ran out" sends the
// customer back to compare a list against a shop. The checkout reads Title and
// says the sentence from the theme's catalogue, in the language of the page;
// Error is for logs and wrapping.
type ErrOutOfStock struct{ Title string }

func (e ErrOutOfStock) Error() string {
	return e.Title + " is no longer available in the quantity needed"
}

// ErrCartEmpty is what Place returns when the basket has no orderable line
// inside the order's transaction, among other reasons because another submit of
// the same basket committed first.
var ErrCartEmpty = errors.New("the basket is empty")

// Customer is what the buyer entered.
type Customer struct {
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
}

// Order is a placed order.
type Order struct {
	ID        int64
	WebsiteID int64
	Number    string
	// Token is what the confirmation link carries. Unlike Number it cannot
	// be counted up to.
	Token    string
	Audience Audience
	Currency string
	Customer Customer

	Totals    Totals
	VATExempt bool

	Status           string
	PaymentMethod    string
	PaymentStatus    string
	PaymentReference string
	ReturnPolicy     string

	Items     []OrderItem
	CreatedAt time.Time
	UpdatedAt time.Time

	// ErasedAt is when the customer's contact data was erased: the order
	// stays as the record of the invoice, without e-mail
	// and phone, and its confirmation link no longer opens it. Nil for an
	// order that was not erased.
	ErasedAt *time.Time
	// RetainUntil is the date the erasure told the person the order is kept
	// until; the retention job deletes it from then on. Nil when not erased.
	RetainUntil *time.Time
}

// OrderItem is one frozen line.
type OrderItem struct {
	ID        int64
	ProductID *int64
	Title     string
	Subtitle  string
	SKU       string
	Quantity  int
	TaxRate   money.TaxRate
	UnitGross money.Amount
	UnitNet   money.Amount
	LineNet   money.Amount
	LineTax   money.Amount
	LineGross money.Amount
}

// OrderStore reads and writes orders.
type OrderStore struct {
	carts *CartStore
	now   func() time.Time
}

// NewOrderStore creates an order store.
func NewOrderStore(carts *CartStore) *OrderStore { return &OrderStore{carts: carts} }

func (s *OrderStore) clock() time.Time {
	if s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

// OrderHook is work that has to commit or roll back with the order it is given.
//
// It runs inside Place's write transaction and may use only that transaction,
// never DB.Write: the write pool has one connection, and Place is holding it. An
// error from a hook refuses the order as a whole.
type OrderHook func(ctx context.Context, tx *sql.Tx, order *Order) error

// Place turns a basket into an order.
//
// Everything happens in one transaction: the order, its frozen lines, the stock
// decrements and the emptying of the basket. Anything less leaves a shop that
// has taken an order it cannot ship, or has reserved goods for an order that
// was never written — and the two are indistinguishable afterwards.
//
// The lines ordered are the ones the basket holds inside that transaction, not
// the ones in cart: the caller read those before it, and another submit of the
// same basket may have ordered them since. Only cart's identity is taken from
// the argument.
//
// The stock check is a conditional UPDATE rather than a read followed by a
// write, so two people buying the last piece at the same moment cannot both
// succeed. The one who loses is told which article, not merely that something
// went wrong.
//
// The hooks run last, when the order and its lines are written and the basket is
// empty; see OrderHook.
func (s *OrderStore) Place(ctx context.Context, websiteID int64, set Settings,
	audience Audience, cart *Cart, customer Customer, method string, hooks ...OrderHook) (*Order, error) {

	if cart.Empty() {
		return nil, ErrCartEmpty
	}

	now := s.clock()

	tx, err := s.carts.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin order: %w", err)
	}
	defer tx.Rollback()

	// Read the lines again, now that no other order can be written until this
	// one commits: the transaction begins immediately on the only write
	// connection. Everything up to the commit goes through tx, because a
	// statement on the write pool would wait for the connection held here.
	items, err := s.carts.items(ctx, tx, cart.ID)
	if err != nil {
		return nil, err
	}
	current := &Cart{ID: cart.ID, Token: cart.Token, Items: items}
	if current.Empty() {
		return nil, ErrCartEmpty
	}
	totals := current.Total(set, audience)

	// Reserve the goods first. Writing the order and then finding the stock
	// gone would mean rolling back a number that has already been shown.
	for _, it := range current.Items {
		if it.Product.Stock == nil {
			continue
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE products SET stock = stock - $1
			 WHERE id = $2 AND stock IS NOT NULL AND stock >= $1`,
			it.Quantity, it.Product.ID)
		if err != nil {
			return nil, fmt.Errorf("reserve stock: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrOutOfStock{Title: it.Product.Title}
		}
	}

	exempt := 0
	if set.VATExempt {
		exempt = 1
	}
	insert := func(number, token string) (sql.Result, error) {
		return tx.ExecContext(ctx,
			`INSERT INTO orders (website_id, number, token, audience, currency,
			email, name, company, vat_number, phone,
			street, postal_code, city, country, note,
			items_net, items_tax, items_gross,
			shipping_net, shipping_tax, shipping_gross,
			total_net, total_tax, total_gross, vat_exempt,
			status, payment_method, payment_status, return_policy,
			created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,
		         $15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31)`,
			websiteID, number, token, string(audience), set.Currency.Code,
			customer.Email, customer.Name, customer.Company, customer.VATNumber, customer.Phone,
			customer.Street, customer.PostalCode, customer.City, customer.Country, customer.Note,
			int64(totals.ItemsNet), int64(totals.ItemsTax), int64(totals.ItemsGross),
			int64(totals.ShippingNet), int64(totals.ShippingTax), int64(totals.ShippingGross),
			int64(totals.TotalNet), int64(totals.TotalTax), int64(totals.TotalGross), exempt,
			OrderNew, method, PaymentOpen, set.ReturnPolicy,
			now.Format(timeLayout), now.Format(timeLayout))
	}

	number, n, err := nextOrderNumber(ctx, tx, now, 0)
	if err != nil {
		return nil, err
	}
	token, err := newOrderToken()
	if err != nil {
		return nil, err
	}
	res, err := insert(number, token)
	if isUniqueConstraint(err) {
		// With the numeric maximum, read inside this immediate write
		// transaction, a collision should not happen. The retry is the cheap
		// guard for a row the maximum did not see (an imported number that
		// the maximum ignores, or a concurrent writer). It starts above the
		// number that just failed, so it moves on and does not compute the
		// same one again. It runs once, so a broken table cannot loop on the
		// only write connection; SQLite aborts only the failed statement, so
		// the transaction and its stock reservations stay.
		if number, _, err = nextOrderNumber(ctx, tx, now, n); err != nil {
			return nil, err
		}
		if token, err = newOrderToken(); err != nil {
			return nil, err
		}
		res, err = insert(number, token)
	}
	if err != nil {
		return nil, fmt.Errorf("create order: %w", err)
	}
	orderID, _ := res.LastInsertId()

	order := &Order{
		ID: orderID, WebsiteID: websiteID, Number: number, Token: token,
		Audience: audience, Currency: set.Currency.Code, Customer: customer,
		Totals: totals, VATExempt: set.VATExempt,
		Status: OrderNew, PaymentMethod: method, PaymentStatus: PaymentOpen,
		ReturnPolicy: set.ReturnPolicy,
		CreatedAt:    now, UpdatedAt: now,
	}

	for i, it := range current.Items {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO order_items (order_id, product_id, title, subtitle, sku,
				quantity, tax_bp, unit_gross, unit_net, line_net, line_tax, line_gross, position)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			orderID, it.Product.ID, it.Product.Title, it.Product.Subtitle, it.Product.SKU,
			it.Quantity, int(it.Line.Rate), int64(it.Line.UnitGross), int64(it.Line.UnitNet),
			int64(it.Line.Net), int64(it.Line.Tax), int64(it.Line.Gross), i); err != nil {
			return nil, fmt.Errorf("create order item: %w", err)
		}
		id := it.Product.ID
		order.Items = append(order.Items, OrderItem{
			ProductID: &id, Title: it.Product.Title, Subtitle: it.Product.Subtitle,
			SKU: it.Product.SKU, Quantity: it.Quantity, TaxRate: it.Line.Rate,
			UnitGross: it.Line.UnitGross, UnitNet: it.Line.UnitNet,
			LineNet: it.Line.Net, LineTax: it.Line.Tax, LineGross: it.Line.Gross,
		})
	}

	cleared, err := tx.ExecContext(ctx,
		`DELETE FROM cart_items WHERE cart_id = $1`, current.ID)
	if err != nil {
		return nil, fmt.Errorf("clear cart: %w", err)
	}
	removed, err := cleared.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("clear cart: %w", err)
	}
	// Fewer rows than lines read means somebody else emptied the basket, and
	// this order is not to be written.
	if removed < int64(len(current.Items)) {
		return nil, ErrCartEmpty
	}

	for _, hook := range hooks {
		if err := hook(ctx, tx, order); err != nil {
			return nil, fmt.Errorf("order %s: %w", order.Number, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit order: %w", err)
	}
	return order, nil
}

// isUniqueConstraint reports whether err is a UNIQUE constraint violation, by
// SQLite's extended result code and never by the text of the message (the
// looser isUniqueViolation of product.go reads the text and also matches a
// message that merely says "unique").
func isUniqueConstraint(err error) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// nextOrderNumber produces "2026-0001", counting within the calendar year, and
// returns the count it used so a caller that has to ask again can pass it back
// as after.
//
// Derived from what is already stored rather than from a counter table: a
// counter that drifts out of step with the orders is a second source of truth,
// and the query is one scan of the year's range of the UNIQUE index per order
// placed.
//
// The maximum is taken numerically. As text "2026-9999" sorts above
// "2026-10000", so from the 10,000th order of a year the generator would have
// handed out 10000 again and every checkout of the installation would have hit
// the UNIQUE index until New Year. The format stays "%04d": it simply grows to
// five digits, so the numbers that customers, invoices and admin URLs already
// carry keep their shape.
//
// The range is year+"-" up to year+".", the dot being the character that sorts
// directly after the dash, so it holds exactly that year's numbers.
//
// Only a suffix of one to nine digits counts. Anything else (letters, a minus
// sign, nineteen digits that SQLite clamps to the largest integer) is a number
// somebody edited by hand: it is ignored rather than allowed to wrap the
// counter negative, which would hand out the same number to every checkout
// from then on. The count therefore stays below a billion and n cannot
// overflow.
//
// It must run inside the write transaction of Place, which is what serialises
// the read and the insert that follows it.
func nextOrderNumber(ctx context.Context, tx *sql.Tx, now time.Time, after int) (string, int, error) {
	year := now.Format("2006")
	var last int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(CAST(substr(number, 6) AS INTEGER)), 0)
		 FROM orders WHERE number >= $1 AND number < $2
		   AND length(substr(number, 6)) BETWEEN 1 AND 9
		   AND substr(number, 6) NOT GLOB '*[^0-9]*'`,
		year+"-", year+".").Scan(&last); err != nil {
		return "", 0, fmt.Errorf("read last order number: %w", err)
	}

	n := max(last, after) + 1
	return fmt.Sprintf("%s-%04d", year, n), n, nil
}

// orderColumns is the projection every order scan expects.
const orderColumns = `id, website_id, number, token, audience, currency,
	email, name, company, vat_number, phone,
	street, postal_code, city, country, note,
	items_net, items_tax, items_gross,
	shipping_net, shipping_tax, shipping_gross,
	total_net, total_tax, total_gross, vat_exempt,
	status, payment_method, payment_status, payment_reference, return_policy,
	created_at, updated_at, erased_at, retain_until`

func scanOrder(row interface{ Scan(...any) error }) (*Order, error) {
	var o Order
	var audience string
	var exempt int
	var createdAt, updatedAt string
	var erasedAt, retainUntil sql.NullString

	err := row.Scan(&o.ID, &o.WebsiteID, &o.Number, &o.Token, &audience, &o.Currency,
		&o.Customer.Email, &o.Customer.Name, &o.Customer.Company,
		&o.Customer.VATNumber, &o.Customer.Phone,
		&o.Customer.Street, &o.Customer.PostalCode, &o.Customer.City,
		&o.Customer.Country, &o.Customer.Note,
		&o.Totals.ItemsNet, &o.Totals.ItemsTax, &o.Totals.ItemsGross,
		&o.Totals.ShippingNet, &o.Totals.ShippingTax, &o.Totals.ShippingGross,
		&o.Totals.TotalNet, &o.Totals.TotalTax, &o.Totals.TotalGross, &exempt,
		&o.Status, &o.PaymentMethod, &o.PaymentStatus, &o.PaymentReference,
		&o.ReturnPolicy, &createdAt, &updatedAt, &erasedAt, &retainUntil)
	if err != nil {
		return nil, err
	}
	o.Audience = Audience(audience)
	o.VATExempt = exempt == 1
	o.CreatedAt, _ = time.Parse(timeLayout, createdAt)
	o.UpdatedAt, _ = time.Parse(timeLayout, updatedAt)
	o.ErasedAt = optionalTime(erasedAt)
	o.RetainUntil = optionalTime(retainUntil)
	return &o, nil
}

// optionalTime reads a nullable stored time; NULL, and a value that is not a
// stored time, are nil.
func optionalTime(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t, err := time.Parse(timeLayout, v.String)
	if err != nil {
		return nil
	}
	return &t
}

// newOrderToken returns 16 random bytes as 32 lower-case hex characters.
func newOrderToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("order token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// validToken reports whether s has the shape newOrderToken produces.
func validToken(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// ByToken reads one order by the private token of its confirmation link.
//
// Anything that is not shaped like a token — an order number above all — is
// refused before the database is asked, and the lookup is per website so a
// token from another shop opens nothing.
func (s *OrderStore) ByToken(ctx context.Context, websiteID int64, token string) (*Order, error) {
	if !validToken(token) {
		return nil, nil
	}
	return s.one(ctx, `website_id = $1 AND token = $2`, websiteID, token)
}

// ByNumber reads one order with its lines.
func (s *OrderStore) ByNumber(ctx context.Context, websiteID int64, number string) (*Order, error) {
	return s.one(ctx, `website_id = $1 AND number = $2`, websiteID, number)
}

func (s *OrderStore) one(ctx context.Context, where string, args ...any) (*Order, error) {
	o, err := scanOrder(s.carts.DB.Read.QueryRowContext(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := s.itemsOf(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	o.Items = items
	return o, nil
}

// List returns a website's orders, newest first.
func (s *OrderStore) List(ctx context.Context, websiteID int64, limit int) ([]*Order, error) {
	rows, err := s.carts.DB.Read.QueryContext(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE website_id = $1
		 ORDER BY created_at DESC, id DESC LIMIT $2`, websiteID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *OrderStore) itemsOf(ctx context.Context, orderID int64) ([]OrderItem, error) {
	rows, err := s.carts.DB.Read.QueryContext(ctx,
		`SELECT id, product_id, title, subtitle, sku, quantity, tax_bp,
			unit_gross, unit_net, line_net, line_tax, line_gross
		 FROM order_items WHERE order_id = $1 ORDER BY position, id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OrderItem
	for rows.Next() {
		var it OrderItem
		var productID sql.NullInt64
		var taxBP int
		if err := rows.Scan(&it.ID, &productID, &it.Title, &it.Subtitle, &it.SKU,
			&it.Quantity, &taxBP, &it.UnitGross, &it.UnitNet,
			&it.LineNet, &it.LineTax, &it.LineGross); err != nil {
			return nil, err
		}
		it.TaxRate = money.TaxRate(taxBP)
		if productID.Valid {
			it.ProductID = &productID.Int64
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SetStatus moves an order along.
func (s *OrderStore) SetStatus(ctx context.Context, websiteID, orderID int64, status string) error {
	switch status {
	case OrderNew, OrderPaid, OrderShipped, OrderCancelled:
	default:
		return errors.New("unbekannter Bestellstatus")
	}
	_, err := s.carts.DB.Write.ExecContext(ctx,
		`UPDATE orders SET status = $1, updated_at = $2 WHERE id = $3 AND website_id = $4`,
		status, s.clock().Format(timeLayout), orderID, websiteID)
	return err
}

// SetPayment records what the payment provider said.
func (s *OrderStore) SetPayment(ctx context.Context, orderID int64, state, reference string) error {
	switch state {
	case PaymentOpen, PaymentPaid, PaymentFailed, PaymentRefunded:
	default:
		return errors.New("unbekannter Zahlungsstatus")
	}

	now := s.clock().Format(timeLayout)
	// A paid order moves to 'paid' as well, but only from 'new': an order the
	// operator has already shipped or cancelled must not jump backwards
	// because a webhook arrived late.
	if state == PaymentPaid {
		_, err := s.carts.DB.Write.ExecContext(ctx,
			`UPDATE orders SET payment_status = $1, payment_reference = $2,
			 status = CASE WHEN status = 'new' THEN 'paid' ELSE status END,
			 updated_at = $3 WHERE id = $4`,
			state, reference, now, orderID)
		return err
	}

	_, err := s.carts.DB.Write.ExecContext(ctx,
		`UPDATE orders SET payment_status = $1, payment_reference = $2, updated_at = $3
		 WHERE id = $4`, state, reference, now, orderID)
	return err
}

// CountByStatus reports how many orders of one website stand in one state.
// The bar in the admin shows the new ones; the shop overview shows all four.
func (s *OrderStore) CountByStatus(ctx context.Context, websiteID int64, status string) (int, error) {
	var n int
	err := s.carts.DB.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM orders WHERE website_id = $1 AND status = $2`,
		websiteID, status).Scan(&n)
	return n, err
}
