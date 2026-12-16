// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package outbox

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

func store(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	database := dbtest.OpenAt(t, filepath.Join(dir, "test.sqlite"))
	if _, err := database.Write.Exec(
		`INSERT INTO websites (id, name, description) VALUES (1, 'Laden', '')`); err != nil {
		t.Fatalf("Website anlegen: %v", err)
	}
	return NewStore(database)
}

// clockAt pins the store's clock so backoff can be asserted exactly.
func clockAt(s *Store, t time.Time) { s.now = func() time.Time { return t } }

func queue(t *testing.T, s *Store, recipient string) int64 {
	t.Helper()
	id, err := s.Queue(context.Background(), Mail{
		WebsiteID: 1, Kind: KindOrderCustomer, Recipient: recipient,
		Subject: "Ihre Bestellung", Body: "Vielen Dank.",
	})
	if err != nil {
		t.Fatalf("Queue: %v", err)
	}
	return id
}

func TestQueueAndDue(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "kundin@example.ch")

	due, err := s.Due(ctx, 10)
	if err != nil {
		t.Fatalf("Due: %v", err)
	}
	if len(due) != 1 || due[0].ID != id {
		t.Fatalf("Due lieferte %d Nachrichten", len(due))
	}
	if due[0].Status != StatusPending || due[0].Attempts != 0 {
		t.Errorf("frisch eingestellt: %q / %d Versuche", due[0].Status, due[0].Attempts)
	}
	if due[0].Body != "Vielen Dank." {
		t.Errorf("the text did not come through: %q", due[0].Body)
	}
}

// A message without a recipient is not filed at all. Otherwise a business that
// never entered a notification address collects one undeliverable row per order
// — for ever.
func TestQueueWithoutRecipientIsDropped(t *testing.T) {
	s := store(t)
	id, err := s.Queue(context.Background(), Mail{WebsiteID: 1, Kind: KindOrderOperator})
	if err != nil {
		t.Fatalf("Queue: %v", err)
	}
	if id != 0 {
		t.Errorf("a row was created (id %d)", id)
	}
	due, _ := s.Due(context.Background(), 10)
	if len(due) != 0 {
		t.Errorf("Due returned %d messages with no recipient", len(due))
	}
}

func TestMarkSent(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "kundin@example.ch")

	if err := s.MarkSent(ctx, id); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}

	due, _ := s.Due(ctx, 10)
	if len(due) != 0 {
		t.Error("a sent message is still queued for sending")
	}
	m, err := s.byID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != StatusSent || m.SentAt == nil {
		t.Errorf("Status %q, Zeitpunkt %v", m.Status, m.SentAt)
	}
}

// A failure waits, and the wait grows. Otherwise the server knocks once a
// second at a mail server that cannot manage just now anyway.
func TestFailedMailWaitsLongerEachTime(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	start := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	clockAt(s, start)
	id := queue(t, s, "kundin@example.ch")

	waits := []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}
	for i, want := range waits {
		if err := s.MarkFailed(ctx, id, errors.New("mailserver antwortet nicht")); err != nil {
			t.Fatalf("MarkFailed: %v", err)
		}
		m, err := s.byID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if m.Attempts != i+1 {
			t.Errorf("after %d failures: Attempts = %d", i+1, m.Attempts)
		}
		if got := m.NextAttemptAt.Sub(start); got != want {
			t.Errorf("Versuch %d wartet %v, erwartet %v", i+1, got, want)
		}
		if m.Status != StatusPending {
			t.Errorf("Versuch %d: Status %q, erwartet noch offen", i+1, m.Status)
		}
		if !strings.Contains(m.LastError, "antwortet nicht") {
			t.Errorf("the reason was not recorded: %q", m.LastError)
		}
	}

	// The fifth failure gives up.
	if err := s.MarkFailed(ctx, id, errors.New("endgültig")); err != nil {
		t.Fatal(err)
	}
	m, _ := s.byID(ctx, id)
	if m.Status != StatusFailed {
		t.Errorf("nach %d Versuchen: Status %q, erwartet %q", MaxAttempts, m.Status, StatusFailed)
	}

	// And is not touched again, not even much later.
	clockAt(s, start.Add(30*24*time.Hour))
	if due, _ := s.Due(ctx, 10); len(due) != 0 {
		t.Error("an abandoned message is queued for sending again")
	}
}

// A waiting message is not touched before its time.
func TestDueRespectsTheWait(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	start := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	clockAt(s, start)
	id := queue(t, s, "kundin@example.ch")

	if err := s.MarkFailed(ctx, id, errors.New("kurz weg")); err != nil {
		t.Fatal(err)
	}

	clockAt(s, start.Add(30*time.Second))
	if due, _ := s.Due(ctx, 10); len(due) != 0 {
		t.Error("the message was delivered again before the waiting time was up")
	}

	clockAt(s, start.Add(2*time.Minute))
	if due, _ := s.Due(ctx, 10); len(due) != 1 {
		t.Error("after the waiting time the message was not offered again")
	}
}

func TestRetryPutsAGivenUpMailBack(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "falsch@example.ch")
	for i := 0; i < MaxAttempts; i++ {
		if err := s.MarkFailed(ctx, id, errors.New("kein solcher Empfänger")); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.Retry(ctx, 1, id); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	m, _ := s.byID(ctx, id)
	if m.Status != StatusPending {
		t.Errorf("Status nach Retry: %q", m.Status)
	}
	// The counter has to go back, or the next failure gives up at once again.
	if m.Attempts != 0 {
		t.Errorf("Attempts nach Retry: %d", m.Attempts)
	}
	if due, _ := s.Due(ctx, 10); len(due) != 1 {
		t.Error("after Retry the message is not queued for sending")
	}
}

// What is out is out. Sending a second time would be, for the customer, a
// second order confirmation for an order that exists only once.
func TestRetryRefusesASentMail(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "kundin@example.ch")
	if err := s.MarkSent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(ctx, 1, id); err == nil {
		t.Error("a sent message could be queued again")
	}
}

// Only what was delivered is cleared away. A failure stays standing until
// somebody has looked at it — that is the whole reason for writing it down.
func TestPruneKeepsFailures(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clockAt(s, start)

	verschickt := queue(t, s, "eine@example.ch")
	gescheitert := queue(t, s, "andere@example.ch")
	if err := s.MarkSent(ctx, verschickt); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxAttempts; i++ {
		if err := s.MarkFailed(ctx, gescheitert, errors.New("weg")); err != nil {
			t.Fatal(err)
		}
	}

	clockAt(s, start.Add(90*24*time.Hour))
	n, err := s.Prune(ctx, 30*24*time.Hour)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if n != 1 {
		t.Errorf("Prune entfernte %d Zeilen, erwartet 1", n)
	}
	if _, err := s.byID(ctx, gescheitert); err != nil {
		t.Errorf("the failed message was swept away with the rest: %v", err)
	}
}

func TestForOrder(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	var orderID int64 = 7
	// The order itself does not exist in this test; the field may stay empty,
	// which is why it is set here without a foreign key target.
	if _, err := s.DB.Write.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{KindOrderCustomer, KindOrderOperator} {
		if _, err := s.Queue(ctx, Mail{WebsiteID: 1, Kind: kind, OrderID: &orderID,
			Recipient: "a@b.ch", Subject: "x", Body: "y"}); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.ForOrder(ctx, orderID)
	if err != nil {
		t.Fatalf("ForOrder: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ForOrder lieferte %d Nachrichten", len(got))
	}
	if got[0].Kind != KindOrderCustomer || got[1].Kind != KindOrderOperator {
		t.Errorf("die Reihenfolge stimmt nicht: %q, %q", got[0].Kind, got[1].Kind)
	}
}

// fakeSender counts along and can fail on request.
type fakeSender struct {
	mu         sync.Mutex
	sent       []mail.Message
	fail       error
	configured bool
}

func (f *fakeSender) Configured(context.Context) bool { return f.configured }

func (f *fakeSender) Send(_ context.Context, _ int64, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.sent = append(f.sent, m)
	return nil
}

func TestDispatcherSends(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	queue(t, s, "kundin@example.ch")

	f := &fakeSender{configured: true}
	d := &Dispatcher{Store: s, Sender: f}
	if err := d.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(f.sent) != 1 {
		t.Fatalf("%d messages were handed over", len(f.sent))
	}
	if f.sent[0].To != "kundin@example.ch" || f.sent[0].Subject != "Ihre Bestellung" {
		t.Errorf("handed over wrongly: %+v", f.sent[0])
	}

	// And not once more on the second run.
	if err := d.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 1 {
		t.Errorf("dieselbe Nachricht wurde %d× verschickt", len(f.sent))
	}
}

// Without sending set up nothing is touched — and above all nothing is noted as
// failed. A shop without a mail account is a working shop.
func TestDispatcherWithoutMailAccountLeavesEverythingAlone(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "kundin@example.ch")

	d := &Dispatcher{Store: s, Sender: &fakeSender{configured: false}}
	if err := d.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	m, _ := s.byID(ctx, id)
	if m.Status != StatusPending || m.Attempts != 0 {
		t.Errorf("die Nachricht wurde angefasst: %q, %d Versuche", m.Status, m.Attempts)
	}
}

// A message that does not go out does not hold up the ones behind it.
func TestDispatcherKeepsGoingAfterAFailure(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := queue(t, s, "kundin@example.ch")

	f := &fakeSender{configured: true, fail: errors.New("mailserver antwortet nicht")}
	d := &Dispatcher{Store: s, Sender: f}
	if err := d.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	m, _ := s.byID(ctx, id)
	if m.Attempts != 1 {
		t.Errorf("Attempts = %d, erwartet 1", m.Attempts)
	}
	if !strings.Contains(m.LastError, "antwortet nicht") {
		t.Errorf("der Grund fehlt: %q", m.LastError)
	}
	if m.Status != StatusPending {
		t.Errorf("after one failure: %q", m.Status)
	}
}

func TestDispatcherWithoutStore(t *testing.T) {
	d := &Dispatcher{}
	if err := d.Run(context.Background()); err != nil {
		t.Errorf("ohne Postausgang: %v", err)
	}
}

// --- Der Inhalt der Nachrichten -------------------------------------------

func testOrder() *shop.Order {
	return &shop.Order{
		ID: 7, WebsiteID: 1, Number: "2026-0007", Token: "0123456789abcdef0123456789abcdef", Currency: "CHF",
		Audience: shop.Private,
		Customer: shop.Customer{
			Email: "anna@example.ch", Name: "Anna Meier",
			Street: "Seestrasse 4", PostalCode: "8002", City: "Zürich", Country: "CH",
			Note: "Bitte vormittags liefern.",
		},
		Totals: shop.Totals{
			ItemsGross: 9800, ShippingGross: 1200, TotalGross: 11000,
			TotalNet: 10176, TotalTax: 824,
		},
		Status: shop.OrderNew, PaymentMethod: shop.PayInvoice, PaymentStatus: shop.PaymentOpen,
		Items: []shop.OrderItem{{
			Title: "Hocker Brunni", Subtitle: "Esche geölt", Quantity: 2,
			UnitGross: 4900, LineGross: 9800,
		}},
		CreatedAt: time.Date(2026, 8, 3, 14, 30, 0, 0, time.UTC),
	}
}

func testShop() Shop {
	return Shop{
		Name: "Holzbau Schmidt", URL: "https://example.ch",
		OrderEmail: "bestellungen@example.ch",
		VATNumber:  "CHE-123.456.789 MWST",
		Currency:   money.CurrencyFor("CHF"),
	}
}

func TestForOrderProducesBothMessages(t *testing.T) {
	mails := ForOrder(testShop(), testOrder())
	if len(mails) != 2 {
		t.Fatalf("es entstanden %d Nachrichten", len(mails))
	}

	kundin, betrieb := mails[0], mails[1]
	if kundin.Recipient != "anna@example.ch" {
		t.Errorf("die Kundin bekommt %q", kundin.Recipient)
	}
	if betrieb.Recipient != "bestellungen@example.ch" {
		t.Errorf("der Betrieb bekommt %q", betrieb.Recipient)
	}
	// If the business replies to the notification, the reply has to reach the
	// customer and not the business itself.
	if betrieb.ReplyTo != "anna@example.ch" {
		t.Errorf("Antwortadresse der Meldung: %q", betrieb.ReplyTo)
	}
	if kundin.ReplyTo != "bestellungen@example.ch" {
		t.Errorf("reply address of the confirmation: %q", kundin.ReplyTo)
	}
	if kundin.OrderID == nil || *kundin.OrderID != 7 {
		t.Error("die Nachricht ist keiner Bestellung zugeordnet")
	}
}

func TestCustomerMailSaysWhatMatters(t *testing.T) {
	mails := ForOrder(testShop(), testOrder())
	body := mails[0].Body

	for _, want := range []string{
		"2026-0007",          // Bestellnummer
		"Hocker Brunni",      // die Ware
		"2 × ",               // die Menge
		"CHF\u00a012.00",     // shipping
		"CHF\u00a0110.00",    // die Summe
		"Zahlung: Rechnung",  // how it is paid
		"Rechnung liegt der", // what is expected of her
		"https://example.ch/bestellung/0123456789abcdef0123456789abcdef", // where she can look it up
		"CHE-123.456.789 MWST", // the VAT number in the footer
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(mails[0].Subject, "\n") {
		t.Error("the subject contains a line break")
	}
	if strings.Contains(body, "/bestellung/2026-0007") {
		t.Error("the mail links to the guessable order number")
	}
}

// Anybody can order with somebody else's address, and the confirmation goes
// there. So it repeats nothing the orderer typed: a name or a note would be a
// stranger's text and links, sent from the shop's mail server.
func TestTheConfirmationCarriesNoTextTheOrdererTyped(t *testing.T) {
	typed := shop.Customer{
		Email: "opfer@example.ch", Name: "NAMEMARKE https://evil.example/x",
		Company: "FIRMAMARKE", VATNumber: "UIDMARKE", Phone: "TELEFONMARKE",
		Street: "STRASSEMARKE", PostalCode: "PLZMARKE", City: "ORTMARKE",
		Country: "LANDMARKE", Note: "NOTIZMARKE\n\n\nwww.evil.example",
	}
	marks := []string{"NAMEMARKE", "FIRMAMARKE", "UIDMARKE", "TELEFONMARKE",
		"STRASSEMARKE", "PLZMARKE", "ORTMARKE", "LANDMARKE", "NOTIZMARKE", "evil.example"}

	for _, method := range []string{shop.PayInvoice, shop.PayPrepay, shop.PayPayrexx} {
		o := testOrder()
		o.Customer = typed
		o.PaymentMethod = method
		mails := ForOrder(testShop(), o)
		customer, operator := mails[0], mails[1]

		for _, mark := range marks {
			for field, text := range map[string]string{
				"subject": customer.Subject, "body": customer.Body,
				"sender name": customer.FromName, "reply address": customer.ReplyTo,
			} {
				if strings.Contains(text, mark) {
					t.Errorf("%s: the confirmation's %s repeats %q:\n%s", method, field, mark, text)
				}
			}
		}
		if !strings.HasPrefix(customer.Body, "Guten Tag\n\n") {
			t.Errorf("%s: the greeting names somebody:\n%s", method, customer.Body)
		}
		// The shop still hears all of it.
		for _, mark := range marks {
			if !strings.Contains(operator.Body, mark) {
				t.Errorf("%s: the notification lacks %q:\n%s", method, mark, operator.Body)
			}
		}
	}
}

// With payment in advance the message is the only place the customer ever
// learns where they are supposed to transfer the money.
func TestPrepaymentCarriesTheBankDetails(t *testing.T) {
	s := testShop()
	s.PaymentDetails = "Holzbau Schmidt AG\nCH93 0076 2011 6238 5295 7"
	o := testOrder()
	o.PaymentMethod = shop.PayPrepay

	body := ForOrder(s, o)[0].Body
	if !strings.Contains(body, "CH93 0076 2011 6238 5295 7") {
		t.Errorf("die Kontoangaben fehlen:\n%s", body)
	}
	if !strings.Contains(body, "2026-0007") {
		t.Errorf("der Zahlungszweck fehlt:\n%s", body)
	}
}

// And when the business has not stored it, the message must not pretend that
// everything is in there.
func TestPrepaymentWithoutBankDetailsSaysSo(t *testing.T) {
	o := testOrder()
	o.PaymentMethod = shop.PayPrepay

	body := ForOrder(testShop(), o)[0].Body
	if !strings.Contains(body, "melden uns mit den Zahlungsangaben") {
		t.Errorf("without the account details the hint is missing:\n%s", body)
	}
}

func TestOperatorMailCarriesTheContactDetails(t *testing.T) {
	o := testOrder()
	o.Customer.Phone = "044 123 45 67"
	o.Customer.Company = "Meier AG"
	o.Customer.VATNumber = "CHE-987.654.321 MWST"

	body := ForOrder(testShop(), o)[1].Body
	for _, want := range []string{"Meier AG", "044 123 45 67", "anna@example.ch",
		"CHE-987.654.321", "Rechnung", "offen"} {
		if !strings.Contains(body, want) {
			t.Errorf("in der Meldung fehlt %q:\n%s", want, body)
		}
	}
}

// Without a notification address only the confirmation goes out — and no
// undeliverable second message.
func TestWithoutAnOrderAddressOnlyTheCustomerHears(t *testing.T) {
	s := testShop()
	s.OrderEmail = ""

	mails := ForOrder(s, testOrder())
	if len(mails) != 1 || mails[0].Kind != KindOrderCustomer {
		t.Fatalf("es entstanden %d Nachrichten: %+v", len(mails), mails)
	}
	if mails[0].ReplyTo != "" {
		t.Errorf("Antwortadresse ohne Meldeadresse: %q", mails[0].ReplyTo)
	}
}

// An order without an e-mail address cannot come about through the checkout,
// but it can through the database. Then nothing may go to the empty address.
func TestWithoutACustomerAddressOnlyTheOperatorHears(t *testing.T) {
	o := testOrder()
	o.Customer.Email = ""

	mails := ForOrder(testShop(), o)
	if len(mails) != 1 || mails[0].Kind != KindOrderOperator {
		t.Fatalf("es entstanden %d Nachrichten: %+v", len(mails), mails)
	}
}

func TestShipmentMail(t *testing.T) {
	mails := ForShipment(testShop(), testOrder())
	if len(mails) != 1 {
		t.Fatalf("es entstanden %d Nachrichten", len(mails))
	}
	if !strings.Contains(mails[0].Subject, "unterwegs") {
		t.Errorf("Betreff: %q", mails[0].Subject)
	}
	for _, want := range []string{"Anna Meier", "2026-0007", "Hocker Brunni", "Seestrasse 4"} {
		if !strings.Contains(mails[0].Body, want) {
			t.Errorf("in der Versandmeldung fehlt %q:\n%s", want, mails[0].Body)
		}
	}
}

// A shop not liable for VAT has to say so, not merely leave the tax line out:
// the invoice needs the reason.
func TestExemptShopSaysWhyThereIsNoTax(t *testing.T) {
	o := testOrder()
	o.VATExempt = true
	o.Totals.TotalTax = 0

	body := ForOrder(testShop(), o)[0].Body
	if !strings.Contains(body, "Kleinunternehmen") {
		t.Errorf("the reason for the missing VAT is missing:\n%s", body)
	}
}

// An order carries its own currency. If the shop changes later, an old order
// must not be reprinted in the new one.
func TestOrderKeepsItsOwnCurrency(t *testing.T) {
	s := testShop()
	s.Currency = money.CurrencyFor("EUR")
	o := testOrder() // CHF

	body := ForOrder(s, o)[0].Body
	if !strings.Contains(body, "CHF") {
		t.Errorf("the order was printed in the new currency:\n%s", body)
	}
}

// Retry is reached from the order screen with a message id taken straight from
// a form, so the store is the only thing standing between a mistyped or guessed
// number and somebody else's customer receiving a mail again.
func TestRetryRefusesAMessageOfAnotherWebsite(t *testing.T) {
	s := store(t)
	ctx := context.Background()

	if _, err := s.DB.Write.Exec(
		`INSERT INTO websites (id, name, description) VALUES (2, 'Zweiter Laden', '')`); err != nil {
		t.Fatalf("insert second website: %v", err)
	}
	foreign, err := s.Queue(ctx, Mail{
		WebsiteID: 2, Kind: KindOrderCustomer, Recipient: "kundin-b@example.ch",
		Subject: "Ihre Bestellung", Body: "Vielen Dank.",
	})
	if err != nil {
		t.Fatalf("Queue: %v", err)
	}
	for i := 0; i < MaxAttempts; i++ {
		if err := s.MarkFailed(ctx, foreign, errors.New("kein solcher Empfänger")); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.Retry(ctx, 1, foreign); err == nil {
		t.Error("Retry across websites was accepted")
	}

	m, err := s.byID(ctx, foreign)
	if err != nil {
		t.Fatalf("byID: %v", err)
	}
	if m.Status != StatusFailed {
		t.Errorf("the foreign message was re-queued: status %q", m.Status)
	}
	if m.Attempts != MaxAttempts {
		t.Errorf("the foreign attempt counter was reset to %d", m.Attempts)
	}
	if m.LastError == "" {
		t.Error("the foreign error text was cleared")
	}
}

// queueOrder queues an order's mails the way Place's hook does: through a write
// transaction, committed only when the queue accepted all of them.
func queueOrder(ctx context.Context, s *Store, mails ...Mail) error {
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.QueueOrder(ctx, tx, mails); err != nil {
		return err
	}
	return tx.Commit()
}

func confirmation(websiteID int64, recipient string) Mail {
	return Mail{WebsiteID: websiteID, Kind: KindOrderCustomer, Recipient: recipient,
		Subject: "Ihre Bestellung", Body: "Vielen Dank."}
}

func notification(websiteID int64, recipient string) Mail {
	m := confirmation(websiteID, recipient)
	m.Kind = KindOrderOperator
	return m
}

// rows counts one website's outbox rows of one kind.
func rows(t *testing.T, s *Store, websiteID int64, kind string) int {
	t.Helper()
	var n int
	if err := s.DB.Read.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM outbox WHERE website_id = $1 AND kind = $2`,
		websiteID, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func secondWebsite(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB.Write.Exec(
		`INSERT INTO websites (id, name, description) VALUES (2, 'Zweiter', '')`); err != nil {
		t.Fatalf("second website: %v", err)
	}
}

func TestTheFourthOrderMailToOneAddressIsRefused(t *testing.T) {
	s := store(t)
	secondWebsite(t, s)
	ctx := context.Background()
	first := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	clockAt(s, first)

	const address = "kundin@example.ch"
	for i := range 3 {
		// The operator's notification goes to the same address: it is neither
		// counted nor refused.
		if err := queueOrder(ctx, s, confirmation(1, address), notification(1, address)); err != nil {
			t.Fatalf("order %d: %v", i+1, err)
		}
		clockAt(s, first.Add(time.Duration(i+1)*time.Minute))
	}

	if err := queueOrder(ctx, s, confirmation(1, "Kundin@Example.ch"), notification(1, address)); !errors.Is(err, ErrRecipientLimit) {
		t.Errorf("fourth confirmation = %v; want ErrRecipientLimit", err)
	}
	if got := rows(t, s, 1, KindOrderCustomer); got != 3 {
		t.Errorf("%d confirmations queued, want 3", got)
	}
	if got := rows(t, s, 1, KindOrderOperator); got != 3 {
		t.Errorf("%d notifications queued, want 3", got)
	}
	if err := queueOrder(ctx, s, notification(1, address)); err != nil {
		t.Errorf("a notification alone was refused: %v", err)
	}
	if err := queueOrder(ctx, s, confirmation(2, address)); err != nil {
		t.Errorf("the same address on another website was refused: %v", err)
	}

	// Stamped exactly at the cutoff, the first confirmation still counts.
	clockAt(s, first.Add(RecipientWindow))
	if err := queueOrder(ctx, s, confirmation(1, address)); !errors.Is(err, ErrRecipientLimit) {
		t.Errorf("24 hours after the first = %v; want ErrRecipientLimit", err)
	}
	clockAt(s, first.Add(RecipientWindow+time.Second))
	if err := queueOrder(ctx, s, confirmation(1, address)); err != nil {
		t.Errorf("24 hours and a second after the first: %v", err)
	}
}

// SQLite's NOCASE folds ASCII only, and an address may carry other letters.
func TestTheCapFoldsLettersBeyondASCII(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	for i := range 3 {
		if err := queueOrder(ctx, s, confirmation(1, "jürg@example.ch")); err != nil {
			t.Fatalf("order %d: %v", i+1, err)
		}
	}
	if err := queueOrder(ctx, s, confirmation(1, "JÜRG@example.ch")); !errors.Is(err, ErrRecipientLimit) {
		t.Errorf("fourth confirmation = %v; want ErrRecipientLimit", err)
	}
	if err := queueOrder(ctx, s, confirmation(1, "jörg@example.ch")); err != nil {
		t.Errorf("another address was refused: %v", err)
	}
}

// One mailbox is written many ways, and all of them count against it: the rows
// already stored are compared the same way as the address being ordered with.
func TestTheCapCountsAMailboxHoweverItIsWritten(t *testing.T) {
	spellings := []string{
		"victim@example.com",
		"Victim@EXAMPLE.com",
		"victim+1@example.com",
		"victim+a+b@example.com",
		"victim@example.com.",
		"victim@exam\u00ADple.com", // soft hyphen
		"victim@exam\u200Bple.com", // zero-width space
		"victim@exam\uFE0Fple.com", // variation selector
	}
	ctx := context.Background()

	for _, stored := range spellings {
		s := store(t)
		for range RecipientCap {
			queue(t, s, stored)
		}
		for _, ordered := range spellings {
			if err := queueOrder(ctx, s, confirmation(1, ordered)); !errors.Is(err, ErrRecipientLimit) {
				t.Errorf("%+q stored three times, then %+q = %v; want ErrRecipientLimit", stored, ordered, err)
			}
		}
	}

	s := store(t)
	for _, stored := range []string{"victim+a@example.com", "victim+b@example.com", "victim@example.com"} {
		queue(t, s, stored)
	}
	if err := queueOrder(ctx, s, confirmation(1, "victim+c@example.com")); !errors.Is(err, ErrRecipientLimit) {
		t.Errorf("three tags of one mailbox, then a fourth = %v; want ErrRecipientLimit", err)
	}
	// Other mailboxes, and a local part that only begins with "+": there is
	// nothing in front of it to be the mailbox.
	for range RecipientCap {
		queue(t, s, "+eins@example.com")
	}
	for _, other := range []string{"victim2@example.com", "victim@example.org", "+zwei@example.com"} {
		if err := queueOrder(ctx, s, confirmation(1, other)); err != nil {
			t.Errorf("%s was refused: %v", other, err)
		}
	}

	// The key is for counting only.
	const typed = "Neu+Laden@Example.com"
	if err := queueOrder(ctx, s, confirmation(1, typed)); err != nil {
		t.Fatalf("%s: %v", typed, err)
	}
	var stored string
	if err := s.DB.Read.QueryRowContext(ctx,
		`SELECT recipient FROM outbox ORDER BY id DESC LIMIT 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != typed {
		t.Errorf("the mail goes to %q, want the address as typed %q", stored, typed)
	}
}

func TestParallelOrdersToOneAddressStayWithinTheCap(t *testing.T) {
	s := store(t)
	ctx := context.Background()

	errs := make([]error, 6)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = queueOrder(ctx, s, confirmation(1, "neu@example.ch"))
		}()
	}
	close(start)
	wg.Wait()

	var accepted, refused int
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrRecipientLimit):
			refused++
		default:
			t.Errorf("unexpected: %v", err)
		}
	}
	if accepted != 3 || refused != 3 {
		t.Errorf("%d accepted and %d refused, want 3 and 3", accepted, refused)
	}
	if got := rows(t, s, 1, KindOrderCustomer); got != 3 {
		t.Errorf("%d confirmations queued, want 3", got)
	}
}

// The write pool has one connection, and the order's transaction holds it. A
// QueueOrder that reached for the pool would wait for itself.
func TestQueueOrderWritesThroughTheTransaction(t *testing.T) {
	s := store(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.QueueOrder(ctx, tx, []Mail{
		confirmation(1, "kundin@example.ch"), notification(1, "laden@example.ch"),
	}); err != nil {
		t.Fatalf("QueueOrder: %v", err)
	}
	var within int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox`).Scan(&within); err != nil {
		t.Fatal(err)
	}
	if within != 2 {
		t.Errorf("%d rows inside the transaction, want 2", within)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, s, 1, KindOrderCustomer) + rows(t, s, 1, KindOrderOperator); got != 0 {
		t.Errorf("%d rows left after the rollback, want none", got)
	}
}

func TestAWebsiteSendsAtMostItsHourlyCeiling(t *testing.T) {
	s := store(t)
	secondWebsite(t, s)
	s.SetHourlyCeiling(2)
	ctx := context.Background()
	first := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)

	for i, address := range []string{"eins@example.ch", "zwei@example.ch"} {
		clockAt(s, first.Add(time.Duration(i)*time.Minute))
		if err := queueOrder(ctx, s, confirmation(1, address), notification(1, "laden@example.ch")); err != nil {
			t.Fatalf("order %d: %v", i+1, err)
		}
	}

	third := confirmation(1, "drei@example.ch")
	if err := queueOrder(ctx, s, third); !errors.Is(err, ErrWebsiteLimit) {
		t.Errorf("third confirmation in the hour = %v; want ErrWebsiteLimit", err)
	}
	if got := rows(t, s, 1, KindOrderCustomer); got != 2 {
		t.Errorf("%d confirmations queued, want 2", got)
	}
	if err := queueOrder(ctx, s, notification(1, "laden@example.ch")); err != nil {
		t.Errorf("a notification alone was refused: %v", err)
	}
	if err := queueOrder(ctx, s, confirmation(2, "drei@example.ch")); err != nil {
		t.Errorf("another website was refused: %v", err)
	}

	clockAt(s, first.Add(time.Hour))
	if err := queueOrder(ctx, s, third); !errors.Is(err, ErrWebsiteLimit) {
		t.Errorf("an hour after the first = %v; want ErrWebsiteLimit", err)
	}
	clockAt(s, first.Add(time.Hour+time.Second))
	if err := queueOrder(ctx, s, third); err != nil {
		t.Errorf("an hour and a second after the first: %v", err)
	}

	// Below 1 is the default again, which is far above what is queued here.
	s.SetHourlyCeiling(0)
	if got := s.hourlyCeiling(); got != DefaultHourlyCeiling {
		t.Errorf("ceiling = %d, want %d", got, DefaultHourlyCeiling)
	}
	if err := queueOrder(ctx, s, confirmation(1, "vier@example.ch")); err != nil {
		t.Errorf("under the default ceiling: %v", err)
	}
}

// Anybody can order with somebody else's address. The person who gets that
// confirmation is told to pay nothing and to say so, in the language of the
// page the order was placed on.
func TestTheConfirmationTellsANonOrdererWhatToDo(t *testing.T) {
	const sentence = "If you did not place this order, pay nothing and reply to this e-mail to let us know."
	languages := []string{"de", "fr", "it", "es", "en"}

	for _, lang := range languages {
		want := i18n.T(lang, sentence)
		if lang != "en" && want == sentence {
			t.Errorf("%s: the catalogue does not translate the sentence", lang)
		}
		if strings.Contains(want, "http") || strings.Contains(want, "@") {
			t.Errorf("%s: the sentence asks to follow or to write somewhere else: %q", lang, want)
		}

		s := testShop()
		s.Lang = lang
		mails := ForOrder(s, testOrder())
		customer, operator := mails[0].Body, mails[1].Body
		if got := strings.Count(customer, want); got != 1 {
			t.Errorf("%s: the confirmation says %q %d times, want once:\n%s", lang, want, got, customer)
			continue
		}
		at := strings.Index(customer, want)
		if at < strings.Index(customer, "Gesamt:") || at > strings.Index(customer, "Freundliche Grüsse") {
			t.Errorf("%s: the sentence is not between the order and the signature:\n%s", lang, customer)
		}
		shipped := ForShipment(s, testOrder())[0].Body
		for _, other := range languages {
			if o := i18n.T(other, sentence); strings.Contains(operator, o) || strings.Contains(shipped, o) {
				t.Errorf("%s: another message carries the sentence %q", lang, o)
			}
		}
	}
}
