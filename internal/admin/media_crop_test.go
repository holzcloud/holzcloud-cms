// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/holzcloud/holzcloud-cms/internal/media"
)

// seedImage creates an image file together with its row, the way an upload would.
func seedImage(t *testing.T, h *Handler, websiteID int64, name string, w, hgt int) *media.Media {
	t.Helper()
	dir := media.WebsiteDir(h.cfg.DataDir, websiteID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	img := image.NewRGBA(image.Rect(0, 0, w, hgt))
	for y := 0; y < hgt; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{120, 160, 90, 255})
		}
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	f.Close()

	m, err := h.mediaStore.Create(context.Background(), websiteID, name, name, "image/jpeg", 1000, "hash-"+name)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := h.mediaStore.SaveVariants(context.Background(), dir, m.ID, w, hgt, nil); err != nil {
		t.Fatalf("SaveVariants: %v", err)
	}
	m, _ = h.mediaStore.GetByID(context.Background(), m.ID)
	return m
}

func cropRequest(t *testing.T, m *media.Media, values url.Values) *http.Request {
	t.Helper()
	return postForm("/admin/websites/1/media/1/zuschnitt", values, map[string]string{
		"id": strconv.FormatInt(m.WebsiteID, 10), "mediaID": strconv.FormatInt(m.ID, 10),
	})
}

// Der ganze Weg: zuschneiden, Datei auf der Platte, Eintrag in der Datenbank.
func TestZuschnittSchneidetUndMerktEsSich(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form":           {"1-1"},
		"naehe":          {"100"},
		"drehung":        {"0"},
		"fokus_x":        {"10"},
		"fokus_y":        {"70"},
		"gezeigt_breite": {"0"},
	}))

	nach, err := h.mediaStore.GetByID(context.Background(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if nach.Width != nach.Height {
		t.Errorf("kein Quadrat: %d × %d", nach.Width, nach.Height)
	}
	if nach.Width != 600 {
		t.Errorf("the square is %d wide, want 600", nach.Width)
	}
	if nach.Crop.Ratio != "1-1" || nach.Crop.FocusX != 10 || nach.Crop.FocusY != 70 {
		t.Errorf("the decision was not remembered: %+v", nach.Crop)
	}
	if !nach.IsCropped() {
		t.Error("the image does not count as cropped")
	}

	// And the original lies beside it, untouched.
	dir := media.WebsiteDir(h.cfg.DataDir, ws.ID)
	ow, oh, err := media.Dimensions(filepath.Join(dir, media.SourceName("weide.jpg")))
	if err != nil {
		t.Fatalf("das Original fehlt: %v", err)
	}
	if ow != 1600 || oh != 600 {
		t.Errorf("the original is %d × %d", ow, oh)
	}
}

// Clicking the image is the actual way this is used. The browser sends it in
// pixels of the display; that has to become a percentage.
func TestAClickOnTheImageSetsTheFocus(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form":           {""},
		"fokus_x":        {"50"},
		"fokus_y":        {"50"},
		"gezeigt_breite": {"640"},
		"gezeigt_hoehe":  {"240"},
		// A click on a quarter of the width and three quarters of the height.
		"fokus.x": {"160"},
		"fokus.y": {"180"},
	}))

	nach, _ := h.mediaStore.GetByID(context.Background(), m.ID)
	if nach.Crop.FocusX != 25 || nach.Crop.FocusY != 75 {
		t.Errorf("Fokus = %d/%d, want 25/75", nach.Crop.FocusX, nach.Crop.FocusY)
	}
}

// From the keyboard an <input type="image"> sends 0,0 — indistinguishable from
// a click in the outermost corner. That must not shift anybody's subject to the
// top left just because they pressed Enter.
func TestTastaturVerschiebtDasMotivNicht(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form":           {""},
		"fokus_x":        {"30"},
		"fokus_y":        {"60"},
		"gezeigt_breite": {"640"},
		"gezeigt_hoehe":  {"240"},
		"fokus.x":        {"0"},
		"fokus.y":        {"0"},
	}))

	nach, _ := h.mediaStore.GetByID(context.Background(), m.ID)
	if nach.Crop.FocusX != 30 || nach.Crop.FocusY != 60 {
		t.Errorf("focus = %d/%d — the typed values were overwritten",
			nach.Crop.FocusX, nach.Crop.FocusY)
	}
}

// A second crop starts from the original again. Otherwise an image would lose
// area and quality every time somebody changed their mind.
func TestZweiterZuschnittGehtWiederVomOriginalAus(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form": {"1-1"}, "naehe": {"200"}, "fokus_x": {"50"}, "fokus_y": {"50"},
	}))
	eng, _ := h.mediaStore.GetByID(context.Background(), m.ID)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, eng, url.Values{
		"form": {""}, "naehe": {"100"}, "fokus_x": {"50"}, "fokus_y": {"50"},
	}))
	weit, _ := h.mediaStore.GetByID(context.Background(), m.ID)

	if weit.Width != 1600 || weit.Height != 600 {
		t.Errorf("der zweite Zuschnitt kam nur auf %d × %d", weit.Width, weit.Height)
	}
	if weit.Width <= eng.Width {
		t.Errorf("the second crop is not larger than the first (%d vs %d)",
			weit.Width, eng.Width)
	}
}

// Resetting brings the uploaded image back — the point for the subject stays,
// because it says where something is, and that holds for the whole image too.
func TestZuruecksetzenBehaeltDenFokus(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form": {"1-1"}, "fokus_x": {"15"}, "fokus_y": {"80"},
	}))
	zugeschnitten, _ := h.mediaStore.GetByID(context.Background(), m.ID)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, zugeschnitten, url.Values{
		"zuruecksetzen": {"1"},
	}))
	nach, _ := h.mediaStore.GetByID(context.Background(), m.ID)

	if nach.Width != 1600 || nach.Height != 600 {
		t.Errorf("nicht wiederhergestellt: %d × %d", nach.Width, nach.Height)
	}
	if nach.IsCropped() {
		t.Errorf("gilt noch als zugeschnitten: %+v", nach.Crop)
	}
	if nach.Crop.FocusX != 15 || nach.Crop.FocusY != 80 {
		t.Errorf("der Fokus ging verloren: %d/%d", nach.Crop.FocusX, nach.Crop.FocusY)
	}
}

// The screen shows the image at a fixed width, because the click comes back in
// pixels of that display — and it has to send the matching height along.
func TestTheCropScreenNamesItsDisplaySize(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	req := httptest.NewRequest(http.MethodGet, "/admin/websites/1/media/1/zuschnitt", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req.SetPathValue("mediaID", strconv.FormatInt(m.ID, 10))
	body := serve(t, h, sm, h.HandleMediaCrop, req).Body.String()

	// The figure has to match the drawn size, or the server converts the click
	// wrongly — which is exactly what happened once, because the stylesheet had
	// scaled the image down.
	width := strconv.Itoa(previewWidth)
	if !strings.Contains(body, `name="gezeigt_breite" value="`+width+`"`) {
		t.Errorf("die Anzeigebreite fehlt:\n%s", body)
	}
	if !strings.Contains(body, `width="`+width+`"`) {
		t.Errorf("the image is not drawn at the stated width:\n%s", body)
	}
	height := strconv.Itoa(600 * previewWidth / 1600)
	if !strings.Contains(body, `name="gezeigt_hoehe" value="`+height+`"`) {
		t.Errorf("the display height is wrong:\n%s", body)
	}
	if !strings.Contains(body, `type="image"`) {
		t.Errorf("das anklickbare Bild fehlt:\n%s", body)
	}
}

// What cannot be decoded gets an explanation instead of controls that would
// fail on submitting.
func TestNichtZuschneidbaresErklaertSichStattZuScheitern(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m, err := h.mediaStore.Create(context.Background(), ws.ID,
		"plan.pdf", "plan.pdf", "application/pdf", 1000, "hash-pdf")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/websites/1/media/1/zuschnitt", nil)
	req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
	req.SetPathValue("mediaID", strconv.FormatInt(m.ID, 10))
	body := serve(t, h, sm, h.HandleMediaCrop, req).Body.String()

	if !strings.Contains(body, "cannot be cropped") {
		t.Errorf("no explanation:\n%s", body)
	}
	if strings.Contains(body, `type="image"`) {
		t.Errorf("es werden trotzdem Bedienelemente angeboten:\n%s", body)
	}
}

// seedWebP stores the shipped transparent WebP as a media row of its own type.
func seedWebP(t *testing.T, h *Handler, websiteID int64) *media.Media {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "media", "testdata", "transparent.webp"))
	if err != nil {
		t.Fatal(err)
	}
	dir := media.WebsiteDir(h.cfg.DataDir, websiteID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.webp"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := h.mediaStore.Create(context.Background(), websiteID, "logo.webp", "logo.webp",
		"image/webp", int64(len(raw)), "hash-logo-webp")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	w, hgt, err := media.Dimensions(filepath.Join(dir, "logo.webp"))
	if err != nil {
		t.Fatalf("Dimensions: %v", err)
	}
	if err := h.mediaStore.SaveVariants(context.Background(), dir, m.ID, w, hgt, nil); err != nil {
		t.Fatalf("SaveVariants: %v", err)
	}
	m, _ = h.mediaStore.GetByID(context.Background(), m.ID)
	return m
}

// servedType asks the public media route for a file and returns the type it
// announces, together with nosniff.
func servedType(t *testing.T, h *Handler, sm *scs.SessionManager, websiteID int64, filename string) (string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/media/x/y", nil)
	req.SetPathValue("websiteID", strconv.FormatInt(websiteID, 10))
	req.SetPathValue("filename", filename)
	rec := serve(t, h, sm, h.HandleMediaServe, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("serve: status %d", rec.Code)
	}
	return rec.Header().Get("Content-Type"), rec.Header().Get("X-Content-Type-Options")
}

// ApplyCrop writes PNG bytes for a WebP source, because the result may be
// transparent. The row has to say so, or the route announces WebP under nosniff
// over bytes that are PNG.
func TestAWebPCropIsStoredAndServedAsWhatItIs(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedWebP(t, h, ws.ID)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form": {"1-1"}, "naehe": {"100"}, "fokus_x": {"50"}, "fokus_y": {"50"},
	}))

	cropped, err := h.mediaStore.GetByID(context.Background(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cropped.MimeType != "image/png" {
		t.Errorf("after the crop the row says %q, want image/png", cropped.MimeType)
	}
	if cropped.Version != m.Version+1 {
		t.Errorf("version %d, want %d: the type and the version change together", cropped.Version, m.Version+1)
	}
	dir := media.WebsiteDir(h.cfg.DataDir, ws.ID)
	raw, err := os.ReadFile(filepath.Join(dir, "logo.webp"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), "\x89PNG\r\n\x1a\n") {
		t.Fatalf("the served file is not PNG: % x", raw[:8])
	}
	ct, nosniff := servedType(t, h, sm, ws.ID, "logo.webp")
	if ct != "image/png" || nosniff != "nosniff" {
		t.Errorf("served as %q with nosniff %q, want image/png and nosniff", ct, nosniff)
	}

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, cropped, url.Values{"zuruecksetzen": {"1"}}))
	back, _ := h.mediaStore.GetByID(context.Background(), m.ID)
	if back.MimeType != "image/webp" {
		t.Errorf("after the restore the row says %q, want image/webp", back.MimeType)
	}
	ct, _ = servedType(t, h, sm, ws.ID, "logo.webp")
	if ct != "image/webp" {
		t.Errorf("after the restore served as %q, want image/webp", ct)
	}
}

// A JPEG crop is a JPEG: no regression from the sniffing.
func TestAJPEGCropKeepsItsType(t *testing.T) {
	h, sm, _, ws := newTestAdmin(t)
	m := seedImage(t, h, ws.ID, "weide.jpg", 1600, 600)

	serve(t, h, sm, h.HandleMediaCropSave, cropRequest(t, m, url.Values{
		"form": {"1-1"}, "naehe": {"100"}, "fokus_x": {"50"}, "fokus_y": {"50"},
	}))
	cropped, _ := h.mediaStore.GetByID(context.Background(), m.ID)
	if cropped.MimeType != "image/jpeg" {
		t.Errorf("the row says %q, want image/jpeg", cropped.MimeType)
	}
	if ct, _ := servedType(t, h, sm, ws.ID, "weide.jpg"); ct != "image/jpeg" {
		t.Errorf("served as %q, want image/jpeg", ct)
	}
}
