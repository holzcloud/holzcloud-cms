// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/plugin/wasmtest"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// The contact form as a plugin, through the whole chain: the token in the text
// becomes the form, /formular accepts the submission, and the message lies
// afterwards in the plugin's own store.
func TestKontaktformularPluginNimmtNachrichtenAn(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)

	// --- the token becomes the form ---
	page := h.plugins.FilterContent(context.Background(), ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "kontakt", Title: "Kontakt",
		HTML: "<p>Schreib uns:</p><p>[[formular:Rohwolle]]</p>",
	})
	if !strings.Contains(page, `<form class="contact-form"`) {
		t.Fatalf("the marker did not become a form:\n%s", page)
	}
	if !strings.Contains(page, `value="Rohwolle"`) {
		t.Errorf("the subject from the marker is not in the field:\n%s", page)
	}
	// A <form> inside a <p> is invalid HTML that the browser reorders.
	if strings.Contains(page, "<p><form") || strings.Contains(page, "<p></p>") {
		t.Errorf("the paragraph around the marker was not replaced with it:\n%s", page)
	}

	// --- der Honigtopf ---
	rec := submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {"Ein Roboter"},
		"email":     {"bot@example.test"},
		"nachricht": {"Günstige Uhren."},
		"website":   {"https://spam.example"}, // die Falle
	})
	// Answered exactly like a success: a robot that learns it was refused
	// learns by that how to get past the filter.
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("the honeypot was not answered like a success: %q", ort)
	}
	if n := messages(t, database); n != 0 {
		t.Errorf("der Roboter hat %d Nachrichten hinterlassen", n)
	}

	// --- eine zu schnelle Absendung ---
	rec = submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, 0)},
		"name":      {"Zu schnell"},
		"email":     {"schnell@example.test"},
		"nachricht": {"Sofort abgeschickt."},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("the too-fast submission was not answered like a success: %q", ort)
	}
	if n := messages(t, database); n != 0 {
		t.Errorf("die zu schnelle Absendung wurde gespeichert (%d)", n)
	}

	// --- an incomplete submission ---
	rec = submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {""},
		"email":     {"eva@example.test"},
		"nachricht": {"Ohne Namen."},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=fehler") {
		t.Errorf("the incomplete submission was accepted: %q", ort)
	}

	// --- eine echte Absendung ---
	rec = submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {"Eva Muster"},
		"email":     {"eva@example.test"},
		"betreff":   {"Rohwolle"},
		"nachricht": {"Habt ihr noch braune Wolle?"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("Status %d, want 303", rec.Code)
	}
	if ort := rec.Header().Get("Location"); ort != "/kontakt?formular=gesendet" {
		t.Errorf("Location = %q", ort)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
		t.Errorf("the 303 answer's policy = %q, want script-src 'none'", csp)
	}
	if n := messages(t, database); n != 1 {
		t.Fatalf("%d Nachrichten gespeichert, want 1", n)
	}

	// --- and it stands on the admin side ---
	out, err := manager.Admin(context.Background(), "kontaktformular",
		plugin.AdminIn{WebsiteID: ws.ID, Method: "GET"})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	for _, wanted := range []string{"Eva Muster", "Rohwolle", "braune Wolle"} {
		if !strings.Contains(out.HTML, wanted) {
			t.Errorf("%q fehlt auf dem Verwaltungsbildschirm:\n%s", wanted, out.HTML)
		}
	}
}

// What a visitor writes is read on the operator's screen. A message with markup
// in it must not become markup there — or the contact form is the way to put
// something into the operator's admin.
func TestNachrichtWirdInDerVerwaltungMaskiert(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)

	submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {`<img src=x onerror="alert(1)">`},
		"email":     {"boese@example.test"},
		"nachricht": {`<script>alert(2)</script>`},
	})

	out, err := manager.Admin(context.Background(), "kontaktformular",
		plugin.AdminIn{WebsiteID: ws.ID, Method: "GET"})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	// The angle bracket is the difference: &lt;script&gt; is text somebody
	// wrote, <script> would be a script in the operator's browser. The host
	// filters once more afterwards — but a plugin that relies on that is a
	// plugin that gets it wrong somewhere else.
	for _, raw := range []string{"<script", "<img"} {
		if strings.Contains(out.HTML, raw) {
			t.Errorf("%s kam ungefiltert durch:\n%s", raw, out.HTML)
		}
	}
}

// --- Aufbau -----------------------------------------------------------------

func formularAufbau(t *testing.T) (*Handler, *db.DB, *domain.Website, *plugin.Manager) {
	t.Helper()
	module := wasmtest.Module(t, "../../plugins/kontaktformular/plugin.wasm")
	raw, err := os.ReadFile("../../plugins/kontaktformular/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.ParseManifest(raw)
	if err != nil {
		t.Fatalf("the shipped manifest is invalid: %v", err)
	}

	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Velowerkstatt")
	// German with French beside it, because a question this plugin has to
	// answer — which language does this visitor read — cannot be asked of a
	// website that has only one.
	store := domain.NewStore(database)
	set := domain.Settings{Locale: "de", ExtraLocales: "fr", TimeZone: "Europe/Zurich",
		OfflineMode: "notfound", PostsPerPage: 10}
	if err := store.UpdateSettings(context.Background(), ws.ID, set); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	ws, err = store.GetWebsite(context.Background(), ws.ID)
	if err != nil {
		t.Fatalf("GetWebsite: %v", err)
	}
	manager := loadPlugin(t, h, database, manifest, module, ws.ID)
	h.SetPlugins(manager)

	// Have the token filled in once: in doing so the plugin draws its signing
	// key, which the tests need afterwards.
	manager.FilterContent(context.Background(), ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "kontakt", Title: "Kontakt", HTML: "<p>[[formular]]</p>",
	})
	return h, database, ws, manager
}

// submit sends a form through the same middleware as the server.
func submit(t *testing.T, h *Handler, ws *domain.Website, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "http://velowerkstatt.test/formular",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(domain.WebsiteToContext(req.Context(), ws))

	rec := httptest.NewRecorder()
	h.PluginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("die Absendung lief am Plugin vorbei bis zum Kern")
	})).ServeHTTP(rec, req)
	return rec
}

// timeToken builds a valid token with the key the plugin drew itself.
//
// The test thereby reaches into the plugin's store. The reason is the time
// trap: it demands three seconds between drawing and submitting, and waiting
// those three seconds out in every test run would be the kind of cost that ends
// with nobody running the tests any more.
func timeToken(t *testing.T, database *db.DB, alter time.Duration) string {
	t.Helper()
	store := plugin.NewStore(database)
	raw, ok, err := store.StoreGet(context.Background(), "kontaktformular", 0, "signaturschluessel")
	if err != nil || !ok {
		t.Fatalf("the plugin has not drawn a signing key yet (ok=%v, err=%v)", ok, err)
	}
	key, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("the signing key is not readable: %v", err)
	}

	stempel := strconv.FormatInt(time.Now().Add(alter).UTC().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stempel))
	return stempel + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// messages counts what lies in the plugin's store.
func messages(t *testing.T, database *db.DB) int {
	t.Helper()
	var n int
	if err := database.Read.QueryRow(
		`SELECT COUNT(*) FROM plugin_store WHERE plugin_id = 'kontaktformular' AND key LIKE 'nachricht:%'`).
		Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// An enquiry should reach the operator, not merely lie in the admin. The plugin
// may name no address in doing so — that stands in the website's settings, and
// the host puts it in.
func TestAnfrageLandetImPostausgang(t *testing.T) {
	h, database, ws, _ := formularAufbau(t)

	// A mail server that can do nothing but exist: what is checked is what gets
	// queued, not what gets delivered.
	queue := mail.NewQueue(database, mail.NewSender(mail.Config{
		Host: "mail.example.test", From: "cms@example.test",
	}), slog.New(slog.DiscardHandler))
	domains := domain.NewStore(database)
	if err := domains.UpdateSettings(context.Background(), ws.ID, domain.Settings{
		NotifyEmail: "eva@example.test", OfflineMode: "notfound", PostsPerPage: 10,
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	// Read afresh, so that the handler sees the newly set address.
	h.SetNotify(domains, queue)

	submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {"Eva Muster"},
		"email":     {"besucher@example.test"},
		"betreff":   {"Rohwolle"},
		"nachricht": {"Habt ihr noch braune Wolle?"},
	})

	var empfaenger, betreff, rumpf, antwortAn string
	if err := database.Read.QueryRow(
		`SELECT recipient, subject, body, reply_to FROM mail_outbox`).
		Scan(&empfaenger, &betreff, &rumpf, &antwortAn); err != nil {
		t.Fatalf("nichts im Postausgang: %v", err)
	}
	if empfaenger != "eva@example.test" {
		t.Errorf("recipient = %q — the address comes from the settings", empfaenger)
	}
	if !strings.Contains(betreff, "Rohwolle") || !strings.Contains(betreff, ws.Name) {
		t.Errorf("Betreff = %q, erwartet Website-Name und Anliegen", betreff)
	}
	// Replying is one click and not a move into the admin.
	if antwortAn != "besucher@example.test" {
		t.Errorf("Antwortadresse = %q", antwortAn)
	}
	if !strings.Contains(rumpf, "braune Wolle") {
		t.Errorf("der Text fehlt:\n%s", rumpf)
	}
}

// Without a stored address nothing is sent — and that is not a fault but a
// decision of the operator's.
func TestWithoutANotificationAddressNoMail(t *testing.T) {
	h, database, ws, _ := formularAufbau(t)
	h.SetNotify(domain.NewStore(database), mail.NewQueue(database, mail.NewSender(mail.Config{
		Host: "mail.example.test", From: "cms@example.test",
	}), slog.New(slog.DiscardHandler)))

	rec := submit(t, h, ws, url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {"Eva Muster"},
		"email":     {"besucher@example.test"},
		"nachricht": {"Eine Frage."},
	})
	// For the visitor nothing changes: their message has arrived.
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("die Absendung schlug fehl: %q", ort)
	}
	if n := messages(t, database); n != 1 {
		t.Errorf("the message was not stored (%d)", n)
	}

	var offen int
	database.Read.QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&offen)
	if offen != 0 {
		t.Errorf("%d messages in the outbox although no address is configured", offen)
	}
}

// An assembled form: create it, put it into a page, fill it in, and the answers
// stand named on the admin side.
func TestEigenesFormularVonEndeZuEnde(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	ctx := context.Background()

	// --- anlegen ---
	admin := func(form url.Values) plugin.AdminOut {
		t.Helper()
		in := plugin.AdminIn{WebsiteID: ws.ID, Method: "GET"}
		if form != nil {
			in.Method = "POST"
			in.Form = form
		}
		out, err := manager.Admin(ctx, "kontaktformular", in)
		if err != nil {
			t.Fatalf("Admin: %v", err)
		}
		return *out
	}

	if out := admin(url.Values{"neues_formular": {"Anmeldung zum Hoffest"}}); out.FlashError {
		t.Fatalf("Anlegen fehlgeschlagen: %s", out.Flash)
	}

	// Create two fields and fill them in. The editor sends the whole form along
	// with every action, so the same is done here.
	admin(url.Values{"kennung": {"anmeldung-zum-hoffest"}, "name": {"Anmeldung zum Hoffest"},
		"feldaktion": {"neu"}})
	admin(url.Values{"kennung": {"anmeldung-zum-hoffest"}, "name": {"Anmeldung zum Hoffest"},
		"fe0.beschriftung": {"Dein Name"}, "fe0.art": {"text"}, "fe0.pflicht": {"1"},
		"feldaktion": {"neu"}})
	admin(url.Values{"kennung": {"anmeldung-zum-hoffest"}, "name": {"Anmeldung zum Hoffest"},
		"fe0.beschriftung": {"Dein Name"}, "fe0.art": {"text"}, "fe0.pflicht": {"1"},
		"fe1.beschriftung": {"E-Mail"}, "fe1.art": {"email"}, "fe1.pflicht": {"1"},
		"sichern": {"1"}})

	liste := admin(nil)
	_ = liste

	// --- the token becomes the form of one's own ---
	page := manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "hoffest", Title: "Hoffest",
		HTML: "<p>[[formular:anmeldung-zum-hoffest]]</p>",
	})
	for _, wanted := range []string{"Dein Name", "E-Mail", `name="f_dein-name"`, `type="email"`} {
		if !strings.Contains(page, wanted) {
			t.Errorf("%q fehlt im gezeichneten Formular:\n%s", wanted, page)
		}
	}

	// --- ein Pflichtfeld fehlt ---
	rec := submit(t, h, ws, url.Values{
		"seite": {"hoffest"}, "formular": {"anmeldung-zum-hoffest"},
		"gestellt":    {timeToken(t, database, -10*time.Second)},
		"f_dein-name": {"Eva"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=fehler") {
		t.Errorf("the incomplete submission was accepted: %q", ort)
	}

	// --- complete ---
	rec = submit(t, h, ws, url.Values{
		"seite": {"hoffest"}, "formular": {"anmeldung-zum-hoffest"},
		"gestellt":    {timeToken(t, database, -10*time.Second)},
		"f_dein-name": {"Eva Muster"},
		"f_e-mail":    {"eva@example.test"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") ||
		!strings.Contains(ort, "welches=anmeldung-zum-hoffest") {
		t.Errorf("Location = %q", ort)
	}
	if n := messages(t, database); n != 1 {
		t.Fatalf("%d Nachrichten gespeichert", n)
	}

	// --- and the answers stand named on the admin side ---
	out := admin(nil)
	for _, wanted := range []string{"Dein Name", "Eva Muster", "eva@example.test", "Anmeldung zum Hoffest"} {
		if !strings.Contains(out.HTML, wanted) {
			t.Errorf("%q fehlt auf dem Bildschirm:\n%s", wanted, out.HTML)
		}
	}
}

// With a consent sentence set, an assembled form draws the box for it, and what
// is sent with the tick arrives.
func TestAnAssembledFormAsksForTheConsentItRequires(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	ctx := context.Background()
	admin := func(form url.Values) {
		t.Helper()
		if _, err := manager.Admin(ctx, "kontaktformular", plugin.AdminIn{
			WebsiteID: ws.ID, Method: "POST", Form: form,
		}); err != nil {
			t.Fatalf("Admin: %v", err)
		}
	}
	admin(url.Values{"neues_formular": {"Hoffest"}})
	admin(url.Values{"kennung": {"hoffest"}, "name": {"Hoffest"}, "feldaktion": {"neu"}})
	admin(url.Values{"kennung": {"hoffest"}, "name": {"Hoffest"},
		"fe0.beschriftung": {"Dein Name"}, "fe0.art": {"text"}, "sichern": {"1"}})
	admin(url.Values{"einwilligungstext": {"Ich bin einverstanden."}, "einwilligung_sichern": {"1"}})

	drawn := manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "hoffest", Title: "Hoffest", Path: "/hoffest", Lang: "de",
		HTML: "<p>[[formular:hoffest]]</p>",
	})
	if !strings.Contains(drawn, `name="einwilligung"`) || !strings.Contains(drawn, "Ich bin einverstanden.") {
		t.Fatalf("the assembled form does not ask for the consent:\n%s", drawn)
	}

	rec := submit(t, h, ws, url.Values{
		"seite": {"hoffest"}, "formular": {"hoffest"}, "sprache": {"de"},
		"gestellt":     {timeToken(t, database, -10*time.Second)},
		"f_dein-name":  {"Eva Muster"},
		"einwilligung": {"1"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("Location = %q", ort)
	}
	if got := storedMessage(t, database)["einwilligung"]; got != "Ich bin einverstanden." {
		t.Errorf("stored consent = %q", got)
	}
}

// The token stays backwards compatible: what names no form is, as before, a
// pre-filled subject.
func TestATokenWithAnUnknownArgumentStaysTheSubject(t *testing.T) {
	_, _, ws, manager := formularAufbau(t)

	page := manager.FilterContent(context.Background(), ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "wolle", Title: "Wolle",
		HTML: "<p>[[formular:Rohwolle]]</p>",
	})
	if !strings.Contains(page, `value="Rohwolle"`) {
		t.Errorf("the subject was not pre-filled:\n%s", page)
	}
	// What the second check means: the classic renderer ran, the assembled one
	// did not. Looking for two characters somewhere in the document was a poor
	// stand-in for that, and in both directions. The hidden field "gestellt"
	// carries a base64url signature whose alphabet contains f and _, so "f_"
	// stood in it by chance about once in eighty runs and turned CI red without
	// anything being broken. And an assembled form without fields has no field
	// name at all; it would have gone through unnoticed. So what is meant is
	// what is asked: once positively, that the classic form is there, and three
	// times negatively for the traces that zeichnenEigen inevitably leaves.
	if !strings.Contains(page, `<form class="contact-form" method="POST"`) {
		t.Errorf("the plain form was not drawn:\n%s", page)
	}
	for _, trace := range []string{
		`contact-form--`,  // the class zeichnenEigen opens with
		`name="formular"`, // the hidden field that says which form it was
		`name="f_`,        // a field name, in the only position it can have
	} {
		if strings.Contains(page, trace) {
			t.Errorf("an assembled form was drawn, %q is in the page:\n%s", trace, page)
		}
	}
}

// A plugin's screen goes through the host's filter before it lands in the
// admin. An editor whose fields fall away in the process is an editor that
// sends empty values on saving — and you cannot tell that by looking at it.
func TestFormulareditorUeberstehtDenFilterDesHosts(t *testing.T) {
	_, _, ws, manager := formularAufbau(t)
	ctx := context.Background()

	if _, err := manager.Admin(ctx, "kontaktformular", plugin.AdminIn{
		WebsiteID: ws.ID, Method: "POST",
		Form: map[string][]string{"neues_formular": {"Anmeldung zum Hoffest"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Admin(ctx, "kontaktformular", plugin.AdminIn{
		WebsiteID: ws.ID, Method: "POST",
		Form: map[string][]string{
			"kennung": {"anmeldung-zum-hoffest"}, "name": {"Anmeldung zum Hoffest"},
			"feldaktion": {"neu"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	out, err := manager.Admin(ctx, "kontaktformular", plugin.AdminIn{
		WebsiteID: ws.ID, Method: "GET",
		Query: "ansicht=formular&kennung=anmeldung-zum-hoffest",
	})
	if err != nil {
		t.Fatal(err)
	}
	sauber := string(web.SanitizeAdminHTML(out.HTML))

	// Every control without which the editor does not work.
	for _, wanted := range []string{
		`<form method="POST"`,       // the form itself
		`name="kennung"`,            // which form is being edited
		`name="fe0.beschriftung"`,   // the question
		`<select`, `name="fe0.art"`, // the field kind
		`<textarea`, `name="fe0.auswahl"`, // the options
		`type="checkbox"`, `name="fe0.pflicht"`,
		`name="feldaktion" value="neu"`, // add a field
		`name="sichern"`,                // save
		`href="?ansicht=formulare"`,     // back to the list
	} {
		if !strings.Contains(sauber, wanted) {
			t.Errorf("%q did not survive the filter", wanted)
		}
	}
	// And nothing that could execute.
	for _, darfNicht := range []string{"<script", "onclick", "javascript:"} {
		if strings.Contains(sauber, darfNicht) {
			t.Errorf("%q steht im gefilterten Bildschirm", darfNicht)
		}
	}
}

// A German visitor is refused in German, and a French one in French — at the
// field the refusal is about.
//
// A plugin answering in the page's language, end to end, through the real WASM
// module: the
// refusal comes out of check() inside the plugin as a CODE, travels back in the
// address bar, and becomes a sentence where the form is drawn — in the language
// of the page, under the box it concerns. Before v2.1 the sentence itself
// travelled in ?hinweis= and stood once above the form, in English, whatever
// language the page was published in.
func TestAVisitorIsRefusedInTheLanguageOfThePageAtTheRightField(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)

	store := domain.NewStore(database)
	for _, c := range []struct {
		locale, want, notWant string
	}{
		{"de", "Die E-Mail-Adresse sieht nicht richtig aus.", "does not look right"},
		{"fr", "L'adresse e-mail ne semble pas correcte.", "does not look right"},
		{"en", "The e-mail address does not look right.", "sieht nicht richtig aus"},
	} {
		t.Run(c.locale, func(t *testing.T) {
			if err := store.UpdateSettings(context.Background(), ws.ID, domain.Settings{
				Locale: c.locale, TimeZone: "Europe/Berlin",
			}); err != nil {
				t.Fatalf("UpdateSettings: %v", err)
			}
			fresh, err := store.GetWebsite(context.Background(), ws.ID)
			if err != nil || fresh == nil {
				t.Fatalf("GetWebsite: %v", err)
			}

			form := url.Values{
				"seite":     {"kontakt"},
				"pfad":      {"/kontakt"},
				"gestellt":  {timeToken(t, database, -10*time.Second)},
				"name":      {"Anna Beispiel"},
				"email":     {"keine-adresse"}, // what is refused
				"nachricht": {"Guten Tag"},
			}
			req := httptest.NewRequest("POST", "http://velowerkstatt.test/formular",
				strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			// A browser asking for something else entirely. The page wins.
			req.Header.Set("Accept-Language", "it-IT,it;q=0.9")
			req = req.WithContext(domain.WebsiteToContext(req.Context(), fresh))

			rec := httptest.NewRecorder()
			LocaleMiddleware(h.PluginMiddleware(http.HandlerFunc(
				func(http.ResponseWriter, *http.Request) {
					t.Error("the submission went past the plugin to the core")
				}))).ServeHTTP(rec, req)

			where := rec.Header().Get("Location")
			if strings.Contains(where, "hinweis=") {
				t.Errorf("the address bar still carries a finished sentence: %s", where)
			}
			if !strings.Contains(where, "grund=email-shape") {
				t.Fatalf("the address bar does not name the reason: %s", where)
			}
			if !strings.Contains(where, "feld=email") {
				t.Errorf("the address bar does not name the field: %s", where)
			}

			// And now the page the visitor actually lands on.
			_, query, _ := strings.Cut(where, "?")
			ctx := i18n.WithLang(context.Background(), c.locale)
			page := manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
				WebsiteID: ws.ID, Slug: "kontakt", Title: "Kontakt",
				HTML: "<p>[[formular]]</p>", Query: query,
			})
			// Escaped, because the page is: the French sentence carries an
			// apostrophe and reaches the browser as &#39;.
			if !strings.Contains(page, html.EscapeString(c.want)) {
				t.Errorf("the drawn form does not carry the %s refusal %q:\n%s",
					c.locale, c.want, page)
			}
			if strings.Contains(page, c.notWant) {
				t.Errorf("the drawn form carries the wrong language (%q)", c.notWant)
			}
			// Under the field, not above the form: the message is inside the
			// e-mail field's own box and points at it.
			if !strings.Contains(page, `id="cf-email-why"`) {
				t.Errorf("the refusal is not attached to the e-mail field:\n%s", page)
			}
			if !strings.Contains(page, `aria-describedby="cf-email-why"`) {
				t.Error("the input does not point at its own message")
			}
			if strings.Contains(page, `class="contact-form__notice contact-form__notice--error"`) {
				t.Error("the refusal also stands above the form, so it is said twice")
			}
		})
	}
}

// A conditional field is asked in a second go, and the way there is a GET the
// visitor's own browser sends. Two things had to be true for that to work and
// neither was: the answers of the first step have to be read back out of the
// address, and the Continue button has to point at the page's own address.
func TestAConditionalFieldAppearsOnlyAfterTheAnswerThatAsksForIt(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	ctx := context.Background()

	admin := func(form url.Values) plugin.AdminOut {
		t.Helper()
		in := plugin.AdminIn{WebsiteID: ws.ID, Method: "GET"}
		if form != nil {
			in.Method = "POST"
			in.Form = form
		}
		out, err := manager.Admin(ctx, "kontaktformular", in)
		if err != nil {
			t.Fatalf("Admin: %v", err)
		}
		return *out
	}

	if out := admin(url.Values{"neues_formular": {"Anfrage"}}); out.FlashError {
		t.Fatalf("Anlegen fehlgeschlagen: %s", out.Flash)
	}
	// A choice, and after it a field that is only asked for one of the answers.
	admin(url.Values{"kennung": {"anfrage"}, "name": {"Anfrage"},
		"fe0.beschriftung": {"Worum geht es"}, "fe0.art": {"auswahl"},
		"fe0.auswahl": {"Wolle\nHofführung"}, "fe0.pflicht": {"1"},
		"fe1.beschriftung": {"Wie viel Wolle"}, "fe1.art": {"text"},
		"fe1.zeigt_wenn": {"worum-geht-es"}, "fe1.zeigt_wenn_wert": {"Wolle"},
		"sichern": {"1"}})

	draw := func(query string) string {
		return manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
			WebsiteID: ws.ID, Slug: page.HomeSlug, Title: "Start",
			HTML:  "<p>[[formular:anfrage]]</p>",
			Query: query,
			// What the host gives a filter: the address the page is served
			// under, which for the start page is the root and not /home.
			Path: "/",
		})
	}

	// --- first step: the condition is not met, so the field is not there ---
	erst := draw("")
	if strings.Contains(erst, `name="f_wie-viel-wolle"`) {
		t.Errorf("the conditional field stands in the first step:\n%s", erst)
	}
	if !strings.Contains(erst, `formaction="/"`) {
		t.Errorf("Continue does not point at the page's own address:\n%s", erst)
	}

	// --- the wrong answer keeps it away ---
	andere := draw(url.Values{"formular": {"anfrage"},
		"f_worum-geht-es": {"Hofführung"}}.Encode())
	if strings.Contains(andere, `name="f_wie-viel-wolle"`) {
		t.Errorf("the field appeared for the wrong answer:\n%s", andere)
	}
	if !strings.Contains(andere, `value="Hofführung" selected`) {
		t.Errorf("the answer already given was not kept:\n%s", andere)
	}

	// --- the deciding answer brings it ---
	zweit := draw(url.Values{"formular": {"anfrage"},
		"f_worum-geht-es": {"Wolle"}}.Encode())
	if !strings.Contains(zweit, `name="f_wie-viel-wolle"`) {
		t.Errorf("the conditional field is missing in the second step:\n%s", zweit)
	}

	// --- and nothing is read back for a form the Continue did not belong to ---
	fremd := draw(url.Values{"formular": {"etwas-anderes"},
		"f_worum-geht-es": {"Wolle"}}.Encode())
	if strings.Contains(fremd, `name="f_wie-viel-wolle"`) {
		t.Errorf("a foreign address pre-filled this form:\n%s", fremd)
	}

	// --- submitting: the field that was never asked is not missing ---
	rec := submit(t, h, ws, url.Values{
		"seite": {page.HomeSlug}, "pfad": {"/"}, "formular": {"anfrage"},
		"gestellt":        {timeToken(t, database, -10*time.Second)},
		"f_worum-geht-es": {"Hofführung"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("the submission without the conditional field was refused: %q", ort)
	}
	if n := messages(t, database); n != 1 {
		t.Fatalf("%d Nachrichten gespeichert", n)
	}
}

// Every answer to a submission travels in the address. On the start page that
// address used to be built out of the slug — /home — which the public side
// redirects to / without its query, so the visitor saw the form again and never
// the thank-you or the reason.
func TestTheAnswerToASubmissionGoesToThePagesOwnAddress(t *testing.T) {
	h, database, ws, _ := formularAufbau(t)

	rec := submit(t, h, ws, url.Values{
		"seite": {page.HomeSlug}, "pfad": {"/"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {"Eva"},
		"email":     {"eva@example.test"},
		"nachricht": {"Guten Tag, ich hätte eine Frage zur Wolle."},
	})
	ort := rec.Header().Get("Location")
	if !strings.HasPrefix(ort, "/?") {
		t.Errorf("the answer goes to %q instead of the root", ort)
	}
	if !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("Location = %q", ort)
	}

	// An address out of the submission that would leave this website is not
	// followed: the worst it can do is send somebody to the start page.
	for _, boese := range []string{"//evil.test/", "https://evil.test/", "/../etc", "/a\r\nX-Y: z"} {
		rec := submit(t, h, ws, url.Values{
			"seite": {"kontakt"}, "pfad": {boese},
			"gestellt":  {timeToken(t, database, -10*time.Second)},
			"name":      {"Eva"},
			"email":     {"eva@example.test"},
			"nachricht": {"Noch eine Frage zur Wolle, diesmal etwas länger."},
		})
		if ort := rec.Header().Get("Location"); !strings.HasPrefix(ort, "/?") {
			t.Errorf("%q became the address %q", boese, ort)
		}
	}
}

// The consent sentence is the operator's own text, and one sentence on a
// website published in two languages is a sentence half the visitors cannot
// read. Found in the browser during a theme pass: a French
// page asked, in German, for agreement to store the visitor's details.
func TestTheConsentIsAskedInTheLanguageOfThePage(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	ctx := context.Background()

	admin := func(form url.Values) plugin.AdminOut {
		t.Helper()
		in := plugin.AdminIn{WebsiteID: ws.ID, Method: "GET"}
		if form != nil {
			in.Method = "POST"
			in.Form = form
		}
		out, err := manager.Admin(ctx, "kontaktformular", in)
		if err != nil {
			t.Fatalf("Admin: %v", err)
		}
		return *out
	}

	admin(url.Values{
		"einwilligungstext":    {"Ich bin einverstanden, dass meine Angaben gespeichert werden."},
		"einwilligungstext:fr": {"J'accepte que mes données soient enregistrées."},
		"einwilligung_sichern": {"1"},
	})

	draw := func(lang string) string {
		return manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
			WebsiteID: ws.ID, Slug: "kontakt", Title: "Kontakt",
			HTML: "<p>[[formular]]</p>", Path: "/kontakt", Lang: lang,
		})
	}

	// The sentence the sender read is the one recorded with their message, and
	// the submission goes to /formular, which carries no language of its own —
	// so the form carries the language it was drawn in.
	fr0 := draw("fr")
	if !strings.Contains(fr0, `name="sprache" value="fr"`) {
		t.Errorf("the form does not say which language it was drawn in:\n%s", fr0)
	}

	if de := draw("de"); !strings.Contains(de, "Ich bin einverstanden") {
		t.Errorf("the German page does not carry the German sentence:\n%s", de)
	}
	fr := draw("fr")
	if !strings.Contains(fr, "enregistrées") {
		t.Errorf("the French page does not carry the French sentence:\n%s", fr)
	}
	if strings.Contains(fr, "Ich bin einverstanden") {
		t.Errorf("the French page still carries the German sentence:\n%s", fr)
	}

	// A language the operator wrote nothing for falls back rather than losing
	// the tick box: a form that silently stops asking for consent because a
	// language was added is the worse failure of the two.
	if it := draw("it"); !strings.Contains(it, "Ich bin einverstanden") {
		t.Errorf("a language without its own sentence lost the tick box:\n%s", it)
	}

	// A submission out of the French form records the French sentence, not the
	// one the website's first language happens to carry.
	rec := submit(t, h, ws, url.Values{
		"seite": {"kontakt"}, "pfad": {"/fr/kontakt"}, "sprache": {"fr"},
		"gestellt":     {timeToken(t, database, -10*time.Second)},
		"name":         {"Camille"},
		"email":        {"camille@example.test"},
		"nachricht":    {"Avez-vous encore de la laine brune ?"},
		"einwilligung": {"1"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Fatalf("the French submission was refused: %q", ort)
	}
	if out := admin(nil); !strings.Contains(out.HTML, "enregistrées") {
		t.Errorf("the German sentence was recorded with a French submission:\n%s", out.HTML)
	}

	// A language tag out of a submission that this website does not publish in
	// is a stranger's word and falls back rather than being trusted.
	rec = submit(t, h, ws, url.Values{
		"seite": {"kontakt"}, "pfad": {"/kontakt"}, "sprache": {"xx"},
		"gestellt":     {timeToken(t, database, -10*time.Second)},
		"name":         {"Eva"},
		"email":        {"eva@example.test"},
		"nachricht":    {"Noch eine Frage zur braunen Wolle."},
		"einwilligung": {"1"},
	})
	if ort := rec.Header().Get("Location"); !strings.Contains(ort, "formular=gesendet") {
		t.Errorf("an unknown language tag broke the submission: %q", ort)
	}

	// Emptying the first box takes the tick box off every language.
	admin(url.Values{"einwilligungstext": {""}, "einwilligung_sichern": {"1"}})
	for _, lang := range []string{"de", "fr"} {
		if s := draw(lang); strings.Contains(s, "einwilligung") {
			t.Errorf("%s still asks for consent after it was switched off:\n%s", lang, s)
		}
	}
}

// mailSetup gives the website a notification address, receipts switched on and
// an outbox that only has to exist: what is checked is what gets queued.
func mailSetup(t *testing.T, h *Handler, database *db.DB, ws *domain.Website) {
	t.Helper()
	domains := domain.NewStore(database)
	if err := domains.UpdateSettings(context.Background(), ws.ID, domain.Settings{
		Locale: "de", ExtraLocales: "fr", TimeZone: "Europe/Zurich",
		OfflineMode: "notfound", PostsPerPage: 10,
		NotifyEmail: operatorAddress, ConfirmSenders: true,
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	h.SetNotify(domains, mail.NewQueue(database, mail.NewSender(mail.Config{
		Host: "mail.example.test", From: "cms@example.test",
	}), slog.New(slog.DiscardHandler)))
}

// storedMessage is the one enquiry in the plugin's store, as it was written.
func storedMessage(t *testing.T, database *db.DB) map[string]any {
	t.Helper()
	var raw string
	if err := database.Read.QueryRow(
		`SELECT value FROM plugin_store WHERE plugin_id = 'kontaktformular' AND key LIKE 'nachricht:%'`).
		Scan(&raw); err != nil {
		t.Fatalf("read the message: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("read the message: %v", err)
	}
	return out
}

// enquiry is a submission of the built-in form that passes its checks.
func enquiry(t *testing.T, database *db.DB, name, subject, text string) url.Values {
	t.Helper()
	return url.Values{
		"seite":     {"kontakt"},
		"pfad":      {"/kontakt"},
		"gestellt":  {timeToken(t, database, -10*time.Second)},
		"name":      {name},
		"email":     {"besucher@example.test"},
		"betreff":   {subject},
		"nachricht": {text},
	}
}

// The receipt goes to an address somebody typed into a form, so it repeats
// nothing of what they typed. The operator's notification does.
func TestTheReceiptRepeatsNothingTheSenderTyped(t *testing.T) {
	h, database, ws, _ := formularAufbau(t)
	mailSetup(t, h, database, ws)

	submit(t, h, ws, enquiry(t, database, "MARKE Muster", "MARKE Wolle", "MARKE https://spam.example.test/"))

	notifications, receipts := outboxRows(t, database, ws.ID)
	if len(notifications) != 1 || len(receipts) != 1 {
		t.Fatalf("%d notifications and %d receipts, want one of each", len(notifications), len(receipts))
	}
	if !strings.Contains(notifications[0].subject+notifications[0].body, "MARKE") {
		t.Errorf("the operator's notification lost the enquiry: %+v", notifications[0])
	}
	got := receipts[0]
	if got.recipient != "besucher@example.test" {
		t.Errorf("receipt to %q", got.recipient)
	}
	for _, word := range []string{"MARKE", "spam.example.test"} {
		if strings.Contains(got.subject+got.body, word) {
			t.Errorf("the receipt carries %q: %q / %q", word, got.subject, got.body)
		}
	}
}

// An answer from the Messages screen reaches the sender in the operator's
// words, however many messages that address has had: the mark that says a
// person wrote it survives the way through the sandbox.
func TestTheOperatorsAnswerReachesTheSender(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	mailSetup(t, h, database, ws)
	submit(t, h, ws, enquiry(t, database, "Eva Muster", "Rohwolle", "Habt ihr noch Wolle?"))
	for range receiptRecipientCap {
		if _, err := database.Write.Exec(
			`INSERT INTO mail_outbox (website_id, recipient, subject, body) VALUES (?, ?, 's', 'b')`,
			ws.ID, "besucher@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	_, before := outboxRows(t, database, ws.ID)

	key, _ := storedMessage(t, database)["kennung"].(string)
	out, err := manager.Admin(context.Background(), "kontaktformular", plugin.AdminIn{
		WebsiteID: ws.ID, Method: "POST",
		Form: url.Values{"antworten": {key}, "antwort": {"Ja, fünf Kilo sind noch da."}},
	})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	if out.FlashError {
		t.Errorf("the screen reports a failure: %q", out.Flash)
	}
	_, after := outboxRows(t, database, ws.ID)
	if len(after) != len(before)+1 {
		t.Fatalf("%d messages to the sender, want %d", len(after), len(before)+1)
	}
	got := after[len(after)-1]
	if got.recipient != "besucher@example.test" || !strings.Contains(got.body, "Ja, fünf Kilo sind noch da.") {
		t.Errorf("the answer = %+v", got)
	}
}

// The consent sentence stands inside the public form. Links and simple
// formatting stay; nothing in it reaches the form around it.
func TestTheConsentSentenceCannotReachBeyondItself(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	ctx := context.Background()
	const typed = `Ja, <a href="/datenschutz" onclick="a()">Datenschutz</a>` +
		`<style>form{display:none}</style></label></form>` +
		`<form action="https://example.test/"><input name="passwort">.`
	const want = `Ja, <a href="/datenschutz">Datenschutz</a>.`

	if _, err := manager.Admin(ctx, "kontaktformular", plugin.AdminIn{
		WebsiteID: ws.ID, Method: "POST",
		Form: url.Values{"einwilligungstext": {typed}, "einwilligung_sichern": {"1"}},
	}); err != nil {
		t.Fatalf("Admin: %v", err)
	}

	drawn := manager.FilterContent(ctx, ws.ID, plugin.ContentIn{
		WebsiteID: ws.ID, Slug: "kontakt", Title: "Kontakt",
		HTML: "<p>[[formular]]</p>", Path: "/kontakt", Lang: "de",
	})
	_, block, found := strings.Cut(drawn, `<div class="contact-form__consent">`)
	block, _, closed := strings.Cut(block, `</div>`)
	if !found || !closed {
		t.Fatalf("the form has no consent block:\n%s", drawn)
	}
	if !strings.Contains(block, `<span>`+want+`</span></label>`) {
		t.Errorf("the sentence is not the filtered one:\n%s", block)
	}
	for _, unwanted := range []string{"<style", "display:none", "onclick", "passwort", "example.test", "<form", "</form"} {
		if strings.Contains(block, unwanted) {
			t.Errorf("%q stands in the consent block:\n%s", unwanted, block)
		}
	}
	if open, end := strings.Count(drawn, "<form"), strings.Count(drawn, "</form>"); open != 1 || end != 1 {
		t.Errorf("%d opening and %d closing form tags:\n%s", open, end, drawn)
	}

	form := enquiry(t, database, "Eva Muster", "", "Eine Frage.")
	form.Set("einwilligung", "1")
	submit(t, h, ws, form)
	if got := storedMessage(t, database)["einwilligung"]; got != want {
		t.Errorf("stored consent = %q, want %q", got, want)
	}
}

// The export is separated by semicolons, and what a visitor wrote does not
// start a formula in it.
func TestTheExportIsSeparatedBySemicolonsAndDefused(t *testing.T) {
	h, database, ws, manager := formularAufbau(t)
	submit(t, h, ws, enquiry(t, database, "Eva Muster", "Rohwolle", "=1+1"))

	out, err := manager.Admin(context.Background(), "kontaktformular",
		plugin.AdminIn{WebsiteID: ws.ID, Method: "GET", Query: "ansicht=csv"})
	if err != nil {
		t.Fatalf("Admin: %v", err)
	}
	if out.Download == nil {
		t.Fatal("no download")
	}
	body := out.Download.Body
	if !strings.HasPrefix(body, "\ufeff\"") {
		t.Errorf("the file does not start with the byte-order mark and a quoted cell: %q", body)
	}
	for _, want := range []string{`";"`, `;"Eva Muster";`, `;"'=1+1"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%q missing in %q", want, body)
		}
	}
}
