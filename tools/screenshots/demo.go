// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/album"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/bundle"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/kind"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/term"
	"github.com/holzcloud/holzcloud-cms/internal/tmplmgr"
	"github.com/holzcloud/holzcloud-cms/internal/totp"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

const (
	demoEmail = "shots@example.com"
	// For a server that listens on localhost for half a minute.
	demoPassword = "screenshots-only-password"
	demoHost     = "velo.localhost"
	petraEmail   = "petra.beispiel@example.com"
)

type demo struct {
	db         *db.DB
	website    int64
	pages      map[string]int64 // by slug
	totpSecret string
}

// The prices of the service page, written as the values the website keeps.
var prices = [][3]string{
	{"kleiner-service", "80 Franken", "**80 Franken**"},
	{"grosser-service", "180 Franken", "**180 Franken**"},
	{"stundenansatz", "90 Franken", "90 Franken die Stunde"},
}

// What the demo has beyond sites/beispiel. It is German, like that website, and
// therefore data beside the source and not literals in it (tools/english).
//
//go:embed demo.json
var demoJSON []byte

var extra = func() (e struct {
	// Media are the generated pictures, newest first.
	Media    []bundle.Media       `json:"media"`
	Albums   []bundle.Album       `json:"albums"`
	Types    []bundle.ContentType `json:"content_types"`
	Fields   []bundle.Field       `json:"fields"`
	Products []struct {
		Title, Slug, Picture, Status string
		Price                        money.Amount
		Stock                        int
	} `json:"products"`
	Message   struct{ Subject, Body string } `json:"message"`
	AddedLine string                         `json:"added_line"`
}) {
	if err := json.Unmarshal(demoJSON, &e); err != nil {
		panic("demo.json: " + err.Error())
	}
	return e
}()

// demoBundle is sites/beispiel with everything the screens show added to it,
// packed the way the admin's import expects a website.
func demoBundle(site string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(site, bundle.ManifestName))
	if err != nil {
		return nil, err
	}
	var m bundle.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m.Version = bundle.Version

	for i := range m.Pages {
		if m.Pages[i].Slug != "service" {
			continue
		}
		for _, p := range prices {
			with := strings.Replace(p[2], p[1], "[[wert:"+p[0]+"]]", 1)
			if !strings.Contains(m.Pages[i].Markdown, p[2]) {
				return nil, fmt.Errorf("the service page no longer says %q", p[2])
			}
			m.Pages[i].Markdown = strings.Replace(m.Pages[i].Markdown, p[2], with, 1)
		}
	}
	for _, p := range prices {
		m.Values = append(m.Values, bundle.SiteValue{Key: p[0], Value: p[1]})
	}

	files := map[string][]byte{}
	for _, med := range m.Media {
		if files[med.Filename], err = os.ReadFile(filepath.Join(site, "media", med.Filename)); err != nil {
			return nil, err
		}
	}
	for _, med := range extra.Media {
		if files[med.Filename], err = draws(strings.TrimSuffix(med.Filename, ".jpg")); err != nil {
			return nil, err
		}
		m.Media = append(m.Media, med)
	}
	for i := range m.Media {
		sum := sha256.Sum256(files[m.Media[i].Filename])
		m.Media[i].SHA256 = hex.EncodeToString(sum[:])
	}

	m.Albums, m.Types, m.Fields = extra.Albums, extra.Types, extra.Fields

	manifest, err := json.Marshal(&m)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, content []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(content)
		return err
	}
	if err := add(bundle.ManifestName, manifest); err != nil {
		return nil, err
	}
	for _, med := range m.Media {
		if err := add("media/"+med.Filename, files[med.Filename]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// draws paints one demo picture: a few flat shapes on a 259-unit grid.
func draws(name string) ([]byte, error) {
	rgb := func(v uint32) *image.Uniform {
		return image.NewUniform(color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255})
	}
	const size, k = 800, 800.0 / 259.0
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	sc := func(v int) int { return int(float64(v) * k) }
	rect := func(x0, y0, x1, y1 int, c uint32) {
		draw.Draw(img, image.Rect(sc(x0), sc(y0), sc(x1), sc(y1)), rgb(c), image.Point{}, draw.Src)
	}
	circle := func(cx, cy, r int, c uint32) {
		R := sc(r)
		for y := -R; y <= R; y++ {
			half := int(math.Sqrt(float64(R*R - y*y)))
			draw.Draw(img, image.Rect(sc(cx)-half, sc(cy)+y, sc(cx)+half+1, sc(cy)+y+1), rgb(c), image.Point{}, draw.Src)
		}
	}
	back := func(c uint32) { draw.Draw(img, img.Bounds(), rgb(c), image.Point{}, draw.Src) }
	const dark, green, wood, sand, blue = 0x262626, 0x2f5f4f, 0x6b543e, 0xd8ccba, 0x345e6b

	switch name {
	case "glocke":
		back(0xe1e6ea)
		circle(129, 129, 65, 0xb08d3e)
		circle(129, 129, 23, 0xdab868)
	case "licht":
		back(0xe9e3dc)
		rect(71, 110, 175, 152, dark)
		circle(175, 131, 26, 0xe5af4b)
	case "service-kit":
		back(0xe5eae5)
		rect(106, 70, 152, 76, green)
		rect(65, 88, 194, 195, green)
		for i, c := range []uint32{0xc4825d, 0xf4f4f0, dark, 0xf4f4f0} {
			rect(84+i*26, 114, 97+i*26, 169, c)
		}
	case "laufrad":
		back(0xe8e6e0)
		circle(129, 129, 90, dark)
		circle(129, 129, 76, 0xe8e6e0)
		circle(129, 129, 14, blue)
	case "sattel":
		back(0xeae4dc)
		rect(60, 105, 200, 135, wood)
		rect(120, 135, 136, 200, dark)
	case "velo-02":
		back(sand)
		circle(75, 165, 45, dark)
		circle(185, 165, 45, dark)
		rect(75, 120, 185, 132, green)
	case "werkstatt-02":
		back(sand)
		rect(0, 170, 259, 259, wood)
		rect(40, 60, 120, 150, blue)
	case "werkstatt-03":
		back(sand)
		rect(0, 180, 259, 259, wood)
		rect(30, 50, 225, 66, 0x8b755a)
		rect(150, 96, 210, 180, green)
	default:
		return nil, fmt.Errorf("no drawing called %q", name)
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
	return buf.Bytes(), err
}

// seed builds the demo installation in dataDir, with every date relative to now.
func seed(ctx context.Context, site, dataDir string, now time.Time) (*demo, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	database, err := db.Open(filepath.Join(dataDir, "holzcloud.sqlite"))
	if err != nil {
		return nil, err
	}
	d := &demo{db: database, pages: map[string]int64{}}
	if err := d.fill(ctx, site, dataDir, now); err != nil {
		database.Close()
		return nil, err
	}
	return d, nil
}

func (d *demo) fill(ctx context.Context, site, dataDir string, now time.Time) error {
	if err := db.RunMigrations(d.db.Write); err != nil {
		return err
	}
	templates := tmplmgr.NewStore(d.db, dataDir)
	for _, bt := range tmpl.BuiltinTemplates {
		if _, err := templates.CreateBuiltin(ctx, bt.Name, bt.Slug); err != nil {
			return err
		}
	}

	fields := field.NewStore(d.db)
	stores := bundle.Stores{
		Domains:    domain.NewStore(d.db),
		Pages:      page.NewStore(d.db),
		Menus:      menu.NewStore(d.db),
		Snippets:   snippet.NewStore(d.db),
		Terms:      term.NewStore(d.db),
		Media:      media.NewStore(d.db),
		Albums:     album.NewStore(d.db),
		Fields:     fields,
		Kinds:      kind.NewStore(d.db),
		BlockTypes: block.NewStore(d.db, fields),
		Values:     value.NewStore(d.db),
		Requests:   dsr.NewStore(d.db),
		DataDir:    dataDir,
	}
	archive, err := demoBundle(site)
	if err != nil {
		return err
	}
	report, err := bundle.Import(ctx, stores, bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		return err
	}
	if len(report.Warnings) > 0 {
		return fmt.Errorf("the demo website did not import cleanly: %s", strings.Join(report.Warnings, "; "))
	}
	d.website = report.WebsiteID

	theme, err := templates.GetBySlug(ctx, "weide")
	if err != nil || theme == nil {
		return fmt.Errorf("theme weide: %v", err)
	}
	if err := templates.ActivateForWebsite(ctx, d.website, theme.ID); err != nil {
		return err
	}
	if _, err := stores.Domains.AddDomain(ctx, d.website, demoHost, true); err != nil {
		return err
	}

	users := user.NewStore(d.db, auth.DefaultParams)
	uid, err := users.Create(ctx, "", demoEmail, demoPassword, user.RoleAdmin)
	if err != nil {
		return err
	}
	if err := users.SetLocale(ctx, uid, "en"); err != nil {
		return err
	}
	if d.totpSecret, err = totp.GenerateSecret(); err != nil {
		return err
	}
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	exec := func(query string, args ...any) error {
		_, err := d.db.Write.ExecContext(ctx, query, args...)
		return err
	}
	if err := exec(`UPDATE users SET totp_secret = $1, totp_confirmed_at = $2 WHERE id = $3`,
		d.totpSecret, stamp(now), uid); err != nil {
		return err
	}
	if err := exec(`UPDATE websites SET shop_base = 'laden' WHERE id = $1`, d.website); err != nil {
		return err
	}

	id := func(query string, arg string) (int64, error) {
		var n int64
		err := d.db.Read.QueryRowContext(ctx, query, d.website, arg).Scan(&n)
		if err != nil {
			err = fmt.Errorf("%s: %w", arg, err)
		}
		return n, err
	}
	for _, slug := range []string{"home", "werkstatt", "service", "kontakt"} {
		if d.pages[slug], err = id(`SELECT id FROM pages WHERE website_id = $1 AND slug = $2`, slug); err != nil {
			return err
		}
	}

	// The library sorts by date, so the order of the pictures is set here.
	order := []string{}
	for _, med := range extra.Media {
		order = append(order, strings.TrimSuffix(med.Filename, ".jpg"))
	}
	mediaIDs := map[string]int64{}
	for i, name := range append(order, "velo-01", "werkstatt-01") {
		if mediaIDs[name], err = id(`SELECT id FROM media WHERE website_id = $1 AND filename = $2`, name+".jpg"); err != nil {
			return err
		}
		if err := exec(`UPDATE media SET created_at = $1 WHERE id = $2`,
			stamp(now.Add(-time.Duration(i+1)*5*time.Second)), mediaIDs[name]); err != nil {
			return err
		}
	}
	for slug, name := range map[string]string{"home": "werkstatt-01", "werkstatt": "velo-01"} {
		if err := exec(`INSERT OR IGNORE INTO media_usage (page_id, media_id) VALUES ($1, $2)`,
			d.pages[slug], mediaIDs[name]); err != nil {
			return err
		}
	}

	// Three published products run low, two are drafts. The order is the one
	// the overview lists the low ones in.
	products := shop.NewStore(d.db)
	for i, p := range extra.Products {
		product := &shop.Product{WebsiteID: d.website, Title: p.Title, Slug: p.Slug, PriceGross: p.Price,
			TaxRate: 810, Stock: &p.Stock, Status: p.Status, Position: i}
		if picture, ok := mediaIDs[p.Picture]; ok {
			product.FeaturedMediaID = &picture
		}
		if _, err := products.Create(ctx, product); err != nil {
			return fmt.Errorf("product %s: %w", p.Slug, err)
		}
	}

	if err := d.fillOrders(ctx, now); err != nil {
		return err
	}
	asked := now.AddDate(0, 0, -26)
	return exec(`INSERT INTO form_messages (website_id, page_id, name, email, subject, body, created_at, read_at)
		VALUES ($1, $2, 'Petra Beispiel', $3, $4, $5, $6, $7)`,
		d.website, d.pages["kontakt"], petraEmail, extra.Message.Subject, extra.Message.Body, stamp(asked), stamp(asked.AddDate(0, 0, 1)))
}

type order struct {
	at     time.Time
	name   string // the first name; Petra is the person of the privacy search
	gross  int
	status string
}

// demoOrders is the shop's history, placed by the week so that the revenue
// chart has the same shape whenever it is drawn.
func demoOrders(now time.Time) []order {
	monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 0, 0, 0, 0, now.Location())
	// back is a day of an earlier week; day counts from its Monday.
	back := func(weeks, day, hour int) time.Time {
		return monday.AddDate(0, 0, -7*weeks+day).Add(time.Duration(hour)*time.Hour + 36*time.Minute)
	}
	// ago is a number of full days before now, for what is still unpaid.
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days).Add(-2 * time.Hour) }
	// this is a moment of the running week that has already passed.
	this := func(quarter int) time.Time { return monday.Add(now.Sub(monday) * time.Duration(quarter) / 4) }

	orders := []order{
		{back(9, 2, 15), "Petra", 4500, shop.OrderShipped},
		{back(7, 1, 13), "Hans", 4500, shop.OrderShipped},
		{back(6, 1, 13), "Anna", 6400, shop.OrderShipped},
		{back(5, 1, 13), "Reto", 18000, shop.OrderShipped},
		{back(5, 2, 13), "Petra", 19800, shop.OrderShipped},
		{back(3, 1, 13), "Lea", 6400, shop.OrderShipped},
		{ago(17), "Urs", 9000, shop.OrderNew},
		{back(2, 0, 19), "Nina", 4500, shop.OrderShipped},
		{back(2, 2, 13), "Beat", 1800, shop.OrderCancelled},
		{ago(9), "Sara", 5400, shop.OrderNew},
		{ago(8), "Marc", 6400, shop.OrderNew},
		{this(1), "Eva", 9000, shop.OrderPaid},
		{this(2), "Luca", 5400, shop.OrderShipped},
		{this(3), "Mia", 9000, shop.OrderPaid},
	}
	// Numbers are handed out in the order of time.
	slices.SortStableFunc(orders, func(a, b order) int { return a.at.Compare(b.at) })
	return orders
}

func (d *demo) fillOrders(ctx context.Context, now time.Time) error {
	for i, o := range demoOrders(now) {
		email, name, street := petraEmail, "Petra Beispiel", "Musterweg 1"
		if o.name != "Petra" {
			email = strings.ToLower(o.name) + ".muster@example.com"
			name, street = o.name+" Muster", fmt.Sprintf("Musterweg %d", i+2)
		}
		net := int(math.Round(float64(o.gross) / 1.081))
		paid := shop.PaymentOpen
		if o.status == shop.OrderPaid || o.status == shop.OrderShipped {
			paid = shop.PaymentPaid
		}
		token := make([]byte, 16)
		if _, err := rand.Read(token); err != nil {
			return err
		}
		at := o.at.UTC().Format("2006-01-02T15:04:05Z")
		res, err := d.db.Write.ExecContext(ctx, `INSERT INTO orders (website_id, number, audience, currency,
			email, name, street, postal_code, city, country, items_net, items_tax, items_gross,
			total_net, total_tax, total_gross, status, payment_method, payment_status, created_at, updated_at, token)
			VALUES ($1, $2, 'private', 'CHF', $3, $4, $5, '8000', 'Musterhausen', 'CH', $6, $7, $8,
			$6, $7, $8, $9, 'invoice', $10, $11, $11, $12)`,
			d.website, fmt.Sprintf("%d-%04d", now.Year(), i+1), email, name, street,
			net, o.gross-net, o.gross, o.status, paid, at, hex.EncodeToString(token))
		if err != nil {
			return fmt.Errorf("order %d: %w", i+1, err)
		}
		orderID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := d.db.Write.ExecContext(ctx, `INSERT INTO order_items (order_id, title, quantity, tax_bp,
			unit_gross, unit_net, line_net, line_tax, line_gross)
			VALUES ($1, 'Akkulicht vorne', 1, 810, $2, $3, $3, $4, $2)`,
			orderID, o.gross, net, o.gross-net); err != nil {
			return fmt.Errorf("order %d: %w", i+1, err)
		}
	}
	return nil
}

// prepareWebsiteShots adds two languages for the translation table and writes
// the prices out again, so the SEO check reads the text a visitor would.
func (d *demo) prepareWebsiteShots(ctx context.Context) error {
	if _, err := d.db.Write.ExecContext(ctx, `UPDATE websites SET extra_locales = 'en,fr' WHERE id = $1`, d.website); err != nil {
		return err
	}
	for _, p := range prices {
		marker := "[[wert:" + p[0] + "]]"
		if _, err := d.db.Write.ExecContext(ctx, `UPDATE pages SET content_markdown = replace(content_markdown, $1, $2),
			content_html = replace(content_html, $1, $2),
			search_text = replace(search_text, $1, $2) WHERE id = $3`, marker, p[1], d.pages["service"]); err != nil {
			return err
		}
	}
	return nil
}
