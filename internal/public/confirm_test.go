// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
)

// The copy goes to the sender, and to nobody else.
//
// Four things have to be true and this drives each of them separately, because
// the interesting failures are the ones where three hold and the fourth is
// assumed: a plugin that asks and a website that never switched receipts on, a
// website that did and an address that is not one, and the case where the
// sender's address IS the operator's — which would otherwise send them a
// receipt for their own enquiry.
func TestTheCopyGoesToTheSenderAndNobodyElse(t *testing.T) {
	for _, c := range []struct {
		name           string
		confirmOn      bool
		asked          bool
		replyTo        string
		wantRecipients []string
	}{
		{
			name: "switched on and asked", confirmOn: true, asked: true,
			replyTo:        "anna@example.test",
			wantRecipients: []string{"betrieb@example.test", "anna@example.test"},
		},
		{
			name: "asked, but the operator never switched it on", asked: true,
			replyTo:        "anna@example.test",
			wantRecipients: []string{"betrieb@example.test"},
		},
		{
			name: "switched on, but the plugin did not ask", confirmOn: true,
			replyTo:        "anna@example.test",
			wantRecipients: []string{"betrieb@example.test"},
		},
		{
			name: "switched on, and no address to send to", confirmOn: true, asked: true,
			replyTo:        "not-an-address",
			wantRecipients: []string{"betrieb@example.test"},
		},
		{
			// Otherwise the operator gets two copies, the second addressed as a
			// receipt for their own enquiry.
			name: "the sender is the operator", confirmOn: true, asked: true,
			replyTo:        "BETRIEB@example.test",
			wantRecipients: []string{"betrieb@example.test"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, database := newTestHandler(t)
			ws := seedWebsite(t, database, "Hofladen")
			// A mail server that can do nothing but exist: what is checked is
			// what gets queued, not what gets delivered.
			store := domain.NewStore(database)
			h.SetNotify(store, mail.NewQueue(database, mail.NewSender(mail.Config{
				Host: "mail.example.test", From: "cms@example.test",
			}), slog.New(slog.DiscardHandler)))
			if err := store.UpdateSettings(context.Background(), ws.ID, domain.Settings{
				Locale: "de", TimeZone: "Europe/Berlin",
				NotifyEmail: "betrieb@example.test", ConfirmSenders: c.confirmOn,
			}); err != nil {
				t.Fatalf("UpdateSettings: %v", err)
			}

			queued, confirmed, reason, err := h.NotifyForPlugin(context.Background(), ws.ID,
				plugin.NotifyArg{
					Subject: "Neue Anfrage", Body: "Guten Tag", ReplyTo: c.replyTo,
					Confirm: c.asked, ConfirmSubject: "Ihre Anfrage", ConfirmBody: "Danke",
				})
			if err != nil {
				t.Fatalf("NotifyForPlugin: %v", err)
			}
			if !queued {
				t.Fatalf("the operator's notification was not queued: %q", reason)
			}
			wantConfirmed := len(c.wantRecipients) == 2
			if confirmed != wantConfirmed {
				t.Errorf("confirmed = %v, want %v", confirmed, wantConfirmed)
			}

			got := queuedRecipients(t, database, ws.ID)
			if len(got) != len(c.wantRecipients) {
				t.Fatalf("%d messages queued (%v), want %d (%v)",
					len(got), got, len(c.wantRecipients), c.wantRecipients)
			}
			for i, want := range c.wantRecipients {
				if !strings.EqualFold(got[i], want) {
					t.Errorf("message %d went to %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

// queuedRecipients reads the addresses the outbox holds, oldest first.
func queuedRecipients(t *testing.T, database *db.DB, websiteID int64) []string {
	t.Helper()
	rows, err := database.Read.Query(
		`SELECT recipient FROM mail_outbox WHERE website_id = ? ORDER BY id`, websiteID)
	if err != nil {
		t.Fatalf("reading the outbox: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var to string
		if err := rows.Scan(&to); err != nil {
			t.Fatal(err)
		}
		out = append(out, to)
	}
	return out
}

// The receipt is the one message of this path that a stranger can have sent to
// an address of their choosing. So its words are the host's, and there are only
// so many of them.

const operatorAddress = "betrieb@example.test"

// receiptSite is a website with a notification address and receipts switched on.
func receiptSite(t *testing.T, h *Handler, database *db.DB, name string) *domain.Website {
	t.Helper()
	ws := seedWebsite(t, database, name)
	store := domain.NewStore(database)
	h.SetNotify(store, mail.NewQueue(database, mail.NewSender(mail.Config{
		Host: "mail.example.test", From: "cms@example.test",
	}), slog.New(slog.DiscardHandler)))
	if err := store.UpdateSettings(context.Background(), ws.ID, domain.Settings{
		Locale: "de", TimeZone: "Europe/Berlin",
		NotifyEmail: operatorAddress, ConfirmSenders: true,
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	return ws
}

// visitorFrom is the context of a plugin call made for a request from ip.
func visitorFrom(ip string) context.Context {
	r := httptest.NewRequest(http.MethodPost, "/kontakt", nil)
	r.RemoteAddr = net.JoinHostPort(ip, "40000")
	return withRequest(r.Context(), r)
}

// enquire is what the contact form does with one submission, and says whether a
// receipt was queued. The notification has to go out whatever becomes of it.
func enquire(t *testing.T, h *Handler, ctx context.Context, websiteID int64, from string) bool {
	t.Helper()
	queued, confirmed, reason, err := h.NotifyForPlugin(ctx, websiteID, plugin.NotifyArg{
		Subject: "Neue Anfrage", Body: "Guten Tag", ReplyTo: from,
		Confirm: true, ConfirmSubject: "Ihre Anfrage", ConfirmBody: "Danke",
	})
	if err != nil || !queued {
		t.Fatalf("NotifyForPlugin: queued = %v, reason = %q, err = %v", queued, reason, err)
	}
	return confirmed
}

type outboxRow struct{ recipient, subject, body string }

func outboxRows(t *testing.T, database *db.DB, websiteID int64) (notifications, others []outboxRow) {
	t.Helper()
	rows, err := database.Read.Query(
		`SELECT recipient, subject, body FROM mail_outbox WHERE website_id = ? ORDER BY id`, websiteID)
	if err != nil {
		t.Fatalf("reading the outbox: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.recipient, &r.subject, &r.body); err != nil {
			t.Fatal(err)
		}
		if r.recipient == operatorAddress {
			notifications = append(notifications, r)
		} else {
			others = append(others, r)
		}
	}
	return notifications, others
}

func TestTheReceiptCarriesNothingThePluginHandsOver(t *testing.T) {
	const marker = "SPAMWORD https://spam.example.test/x"
	for name, own := range map[string]string{
		"with the plugin's own receipt":     marker,
		"without a receipt of the plugin's": "",
	} {
		t.Run(name, func(t *testing.T) {
			h, database := newTestHandler(t)
			ws := receiptSite(t, h, database, "Hofladen")

			_, confirmed, _, err := h.NotifyForPlugin(
				i18n.WithLang(visitorFrom("203.0.113.1"), "de"), ws.ID, plugin.NotifyArg{
					Subject: marker, Body: marker, ReplyTo: "anna@example.test",
					Confirm: true, ConfirmSubject: own, ConfirmBody: own,
				})
			if err != nil || !confirmed {
				t.Fatalf("confirmed = %v, err = %v", confirmed, err)
			}
			notifications, receipts := outboxRows(t, database, ws.ID)
			if len(notifications) != 1 || len(receipts) != 1 {
				t.Fatalf("%d notifications and %d receipts", len(notifications), len(receipts))
			}
			if !strings.Contains(notifications[0].subject, marker) || notifications[0].body != marker {
				t.Errorf("the operator's message lost its text: %+v", notifications[0])
			}
			got := receipts[0]
			for _, word := range []string{"SPAMWORD", "spam.example.test"} {
				if strings.Contains(got.subject+got.body, word) {
					t.Errorf("the receipt carries %q: %q / %q", word, got.subject, got.body)
				}
			}
			if want := "Ihre Nachricht an Hofladen ist angekommen"; got.subject != want {
				t.Errorf("subject = %q, want %q", got.subject, want)
			}
			if !strings.Contains(got.body, "hat jemand anderes Ihre Adresse") {
				t.Errorf("body is not the receipt in the page's language: %q", got.body)
			}
		})
	}
}

func TestOneMailboxGetsThreeReceiptsADay(t *testing.T) {
	h, database := newTestHandler(t)
	ws := receiptSite(t, h, database, "Hofladen")

	spellings := []string{
		"anna@example.test", "ANNA@example.test", "anna+x@example.test", "anna@example.test.",
	}
	for i, from := range spellings {
		got := enquire(t, h, visitorFrom("203.0.113."+strconv.Itoa(i+1)), ws.ID, from)
		if want := i < receiptRecipientCap; got != want {
			t.Errorf("enquiry %d (%s): confirmed = %v, want %v", i+1, from, got, want)
		}
	}
	notifications, receipts := outboxRows(t, database, ws.ID)
	if len(notifications) != 4 || len(receipts) != 3 {
		t.Errorf("%d notifications and %d receipts, want 4 and 3", len(notifications), len(receipts))
	}

	other := receiptSite(t, h, database, "Velowerkstatt")
	if !enquire(t, h, visitorFrom("203.0.113.20"), other.ID, "anna@example.test") {
		t.Error("another website's receipt counted against this one")
	}

	if _, err := database.Write.Exec(
		`UPDATE mail_outbox SET created_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-25 hours')`); err != nil {
		t.Fatal(err)
	}
	if !enquire(t, h, visitorFrom("203.0.113.9"), ws.ID, "anna@example.test") {
		t.Error("a day later there is still no receipt")
	}
}

func TestOneNetworkCausesFiveReceiptsAnHour(t *testing.T) {
	h, database := newTestHandler(t)
	ws := receiptSite(t, h, database, "Hofladen")
	sent := 0
	fresh := func() string {
		sent++
		return "p" + strconv.Itoa(sent) + "@example.test"
	}

	for _, c := range []struct {
		name  string
		from  func(i int) string
		other string
	}{
		{"an IPv4 address", func(int) string { return "198.51.100.7" }, "198.51.100.8"},
		{"an IPv6 /64", func(i int) string { return "2001:db8:1:2::" + strconv.Itoa(i+1) }, "2001:db8:1:3::1"},
	} {
		got := 0
		for i := range receiptNetworkPerHour + 3 {
			if enquire(t, h, visitorFrom(c.from(i)), ws.ID, fresh()) {
				got++
			}
		}
		if got != receiptNetworkPerHour {
			t.Errorf("%s: %d receipts, want %d", c.name, got, receiptNetworkPerHour)
		}
		if !enquire(t, h, visitorFrom(c.other), ws.ID, fresh()) {
			t.Errorf("%s: another network got no receipt", c.name)
		}
	}
	if notifications, _ := outboxRows(t, database, ws.ID); len(notifications) != sent {
		t.Errorf("%d notifications for %d enquiries", len(notifications), sent)
	}
}

// A request whose address names no visitor, or no request at all, cannot be
// told apart from the next one: they share one budget per website.
func TestRequestsWithoutANetworkShareOneBudgetPerWebsite(t *testing.T) {
	h, database := newTestHandler(t)
	ws := receiptSite(t, h, database, "Hofladen")
	contexts := []context.Context{
		visitorFrom("127.0.0.1"), visitorFrom("10.0.0.1"), visitorFrom("192.168.1.9"),
		visitorFrom("fe80::1"), context.Background(), visitorFrom("::1"), visitorFrom("172.16.0.2"),
	}
	got := 0
	for i, ctx := range contexts {
		if enquire(t, h, ctx, ws.ID, "p"+strconv.Itoa(i)+"@example.test") {
			got++
		}
	}
	if got != receiptNetworkPerHour {
		t.Errorf("%d receipts, want %d", got, receiptNetworkPerHour)
	}
	other := receiptSite(t, h, database, "Velowerkstatt")
	if !enquire(t, h, context.Background(), other.ID, "q@example.test") {
		t.Error("another website shares the budget")
	}
}

func TestARefusedMailboxDoesNotUseUpTheNetworksBudget(t *testing.T) {
	h, database := newTestHandler(t)
	ws := receiptSite(t, h, database, "Hofladen")
	for i := range receiptRecipientCap {
		enquire(t, h, visitorFrom("203.0.113."+strconv.Itoa(i+1)), ws.ID, "anna@example.test")
	}
	one := visitorFrom("198.51.100.7")
	for range receiptNetworkPerHour + 1 {
		if enquire(t, h, one, ws.ID, "anna@example.test") {
			t.Fatal("a fourth receipt to one mailbox")
		}
	}
	for i := range receiptNetworkPerHour {
		if !enquire(t, h, one, ws.ID, "p"+strconv.Itoa(i)+"@example.test") {
			t.Fatalf("receipt %d of the network was used up by refusals", i+1)
		}
	}
}

// The operator's answer goes out in the operator's words, and no receipt limit
// applies to it. The mark that tells it apart is set for a POST to a plugin's
// admin screen and for nothing else.
func TestTheOperatorsAnswerIsNotAReceipt(t *testing.T) {
	h, database := newTestHandler(t)
	ws := receiptSite(t, h, database, "Hofladen")
	visitor := visitorFrom("198.51.100.7")
	for range receiptRecipientCap {
		enquire(t, h, visitor, ws.ID, "anna@example.test")
	}
	for i := range receiptNetworkPerHour {
		enquire(t, h, visitor, ws.ID, "p"+strconv.Itoa(i)+"@example.test")
	}

	send := func(ctx context.Context, subject, body string) bool {
		t.Helper()
		_, confirmed, _, err := h.NotifyForPlugin(ctx, ws.ID, plugin.NotifyArg{
			Subject: "Beantwortet", Body: "record", ReplyTo: "anna@example.test",
			Confirm: true, ConfirmSubject: subject, ConfirmBody: body,
		})
		if err != nil {
			t.Fatalf("NotifyForPlugin: %v", err)
		}
		return confirmed
	}
	last := func() outboxRow {
		t.Helper()
		_, others := outboxRows(t, database, ws.ID)
		return others[len(others)-1]
	}

	operator := plugin.MarkOperator(visitor, http.MethodPost)
	if !send(operator, "Re: Anfrage", "Ja, gerne.") {
		t.Fatal("the answer was not queued")
	}
	if got := last(); got.subject != "Re: Anfrage" || got.body != "Ja, gerne." {
		t.Errorf("the answer was changed: %+v", got)
	}
	if !send(operator, " ", "Noch etwas.") {
		t.Fatal("an answer without a subject was not queued")
	}
	if got := last(); got.subject != "Your message to Hofladen has arrived" || got.body != "Noch etwas." {
		t.Errorf("answer without a subject = %+v", got)
	}

	// A link on an admin screen is not a form somebody sent, and a POST that
	// brings no text of its own is a receipt like any other: both meet the
	// limits.
	if send(plugin.MarkOperator(visitor, http.MethodGet), "Re: x", "Text") {
		t.Error("a GET was treated as the operator's answer")
	}
	if send(operator, "Re: x", "  ") {
		t.Error("a receipt past the limit was queued for the operator")
	}
}
