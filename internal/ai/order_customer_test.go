// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// What an order says about a person. Every value is one of a kind, so that
// finding it anywhere in an answer can only mean it was handed out.
var secretCustomer = shop.Customer{
	Name: "Zorglinde Quastenflosser", Company: "Quastenwerk Genossenschaft",
	Email: "zorglinde@kunde.invalid", Phone: "+41 79 555 01 23",
	Street: "Hinterquellenweg 77", PostalCode: "94817", City: "Oberfrittlingen",
	Country: "Ruritanien", VATNumber: "CHE-987.654.321",
	Note: "Beim Nachbarn Xaver abgeben",
}

const (
	secretRecipient = "post@empfaenger-q.invalid"
	secretSubject   = "Neue Bestellung 2027-0001 von Zorglinde"
	secretMailError = "550 zorglinde-postfach-voll"
)

func secretValues() []string {
	c := secretCustomer
	return []string{c.Name, c.Company, c.Email, c.Phone, c.Street, c.PostalCode, c.City,
		c.Country, c.VATNumber, c.Note, secretRecipient, secretSubject, secretMailError}
}

func seedOrderWithPeople(s shopSetup) {
	s.fake.order = &shop.Order{
		ID: 1, WebsiteID: s.siteA, Number: "2027-0001", Status: shop.OrderPaid, Currency: "CHF",
		Customer: secretCustomer,
		Items:    []shop.OrderItem{{Title: "Hocker", SKU: "HO-1", Quantity: 2, UnitGross: 4950, LineGross: 9900}},
		Totals: shop.Totals{TotalGross: 9900,
			Breakdown: []money.TaxBreakdown{{Rate: money.RateStandard, Net: 9158, Tax: 742}}},
	}
	s.fake.mails = []outbox.Mail{{
		ID: 7, Kind: "order_notice", Recipient: secretRecipient, Subject: secretSubject,
		Status: outbox.StatusPending, Attempts: 2, LastError: secretMailError,
	}}
}

func answerText(t *testing.T, out map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A customer's data leaves through the order tools only with the permission
// that says so; no level of key implies it, and no tool grants it.
func TestCustomerDataNeedsItsOwnPermission(t *testing.T) {
	s := setUpShop(t)
	seedOrderWithPeople(s)

	list := map[string]any{"website": s.siteA}
	one := map[string]any{"website": s.siteA, "number": "2027-0001"}

	for level, key := range map[string]string{"read": s.read, "content": s.write, "admin": s.admin} {
		for tool, args := range map[string]map[string]any{"list_orders": list, "get_order": one} {
			out, failed := callTool(t, s.ts, key, tool, args)
			if failed {
				t.Fatalf("%s key, %s: %v", level, tool, out["text"])
			}
			text := answerText(t, out)
			for _, v := range secretValues() {
				if strings.Contains(text, v) {
					t.Errorf("%s key, %s: the answer holds %q", level, tool, v)
				}
			}
			order := out
			if tool == "list_orders" {
				order = out["orders"].([]any)[0].(map[string]any)
			}
			if order["number"] != "2027-0001" || order["status"] != shop.OrderPaid ||
				order["total"].(map[string]any)["amount"] != "99.00" {
				t.Errorf("%s key, %s: the order itself is missing: %v", level, tool, order)
			}
			if note, _ := order["customer_withheld"].(string); !strings.Contains(note, "administrator") {
				t.Errorf("%s key, %s: nothing says the customer is withheld: %v", level, tool, order)
			}
			for _, k := range []string{"customer", "customer_name", "customer_email"} {
				if _, has := order[k]; has {
					t.Errorf("%s key, %s: answer has %s", level, tool, k)
				}
			}
			if tool != "get_order" {
				continue
			}
			if len(order["items"].([]any)) != 1 || len(order["tax_breakdown"].([]any)) != 1 {
				t.Errorf("%s key: lines or tax breakdown missing: %v", level, order)
			}
			mail := order["mails"].([]any)[0].(map[string]any)
			if mail["id"] != float64(7) || mail["kind"] != "order_notice" ||
				mail["status"] != outbox.StatusPending || mail["failed"] != true {
				t.Errorf("%s key: mail %v", level, mail)
			}
		}
	}

	// With the permission everything is there, as it was.
	listed, _ := callTool(t, s.ts, s.customers, "list_orders", list)
	first := listed["orders"].([]any)[0].(map[string]any)
	if first["customer_name"] != secretCustomer.Name || first["customer_email"] != secretCustomer.Email {
		t.Errorf("list_orders with the permission: %v", first)
	}
	got, _ := callTool(t, s.ts, s.customers, "get_order", one)
	text := answerText(t, got)
	for _, v := range secretValues() {
		if !strings.Contains(text, v) {
			t.Errorf("get_order with the permission lacks %q", v)
		}
	}
	if _, has := got["customer_withheld"]; has {
		t.Error("get_order with the permission says the customer is withheld")
	}
}

// What a key without the permission may change, it changes without learning
// anything about the customer from the answer.
func TestChangingAnOrderTellsNothingAboutTheCustomer(t *testing.T) {
	s := setUpShop(t)
	seedOrderWithPeople(s)

	for tool, args := range map[string]map[string]any{
		"set_order_status":  {"website": s.siteA, "number": "2027-0001", "status": "shipped"},
		"resend_order_mail": {"website": s.siteA, "number": "2027-0001", "mail": 7},
	} {
		out, failed := callTool(t, s.ts, s.write, tool, args)
		if failed {
			t.Fatalf("%s: %v", tool, out["text"])
		}
		text := answerText(t, out)
		for _, v := range secretValues() {
			if strings.Contains(text, v) {
				t.Errorf("%s: the answer holds %q", tool, v)
			}
		}
	}
}

// The permission comes from the admin screen, the consent page or the server.
// No tool hands it out, and the tools that describe keys say who has it.
func TestNoToolGrantsCustomerData(t *testing.T) {
	in := setUpInstallation(t)
	ctx := context.Background()

	out, failed := callTool(t, in.ts, in.admin, "create_ai_key", map[string]any{"name": "neu", "level": "content"})
	if failed {
		t.Fatalf("create_ai_key: %v", out["text"])
	}
	if out["customer_data"] != false {
		t.Errorf("customer_data = %v", out["customer_data"])
	}
	scope, err := in.tokens.Verify(ctx, out["secret"].(string))
	if err != nil || scope.CustomerData {
		t.Errorf("the new key's scope: %+v, %v", scope, err)
	}

	out, failed = callTool(t, in.ts, in.admin, "create_ai_key", map[string]any{"name": "mehr", "customer_data": true})
	if !failed || !strings.Contains(out["text"].(string), "customer_data") {
		t.Errorf("customer_data was not refused as unknown: %v", out)
	}

	secret, _, err := in.tokens.IssueKey(ctx, KeySpec{Name: "mit Kunden", Level: LevelRead, CustomerData: true})
	if err != nil {
		t.Fatal(err)
	}
	info, _ := callTool(t, in.ts, secret, "key_info", nil)
	if info["customer_data"] != true {
		t.Errorf("key_info of the key with it: %v", info)
	}
	info, _ = callTool(t, in.ts, in.admin, "key_info", nil)
	if info["customer_data"] != false {
		t.Errorf("key_info of the admin key: %v", info)
	}

	listed, _ := callTool(t, in.ts, in.admin, "list_ai_keys", nil)
	for _, raw := range listed["keys"].([]any) {
		k := raw.(map[string]any)
		if want := k["name"] == "mit Kunden"; k["customer_data"] != want {
			t.Errorf("list_ai_keys: %v has customer_data %v", k["name"], k["customer_data"])
		}
	}
}
