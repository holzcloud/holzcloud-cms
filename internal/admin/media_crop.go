// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// Cropping without a mouse.
//
// A drag-a-rectangle tool needs JavaScript, and this project permits htmx and
// nothing else. What replaces it is an <input type="image">: a browser submits
// the coordinates of a click on it as ordinary form fields, so pointing at the
// subject costs no script at all. The rest — which shape, how close in, which
// way up — is three selects.
//
// The keyboard path is not an afterthought. An <input type="image"> reached by
// keyboard submits 0,0, which would silently move the subject to the top left
// corner, so the same values also sit in two number fields that can be typed.

// cropData is the crop screen.
type cropData struct {
	web.LayoutData
	WebsiteID int64
	Media     *media.Media
	Ratios    []media.Ratio
	// Croppable is false for a format the pipeline cannot decode — an SVG, a
	// PDF. The screen then explains that instead of offering controls that
	// would fail on submit.
	Croppable bool
	// Cropped says the upload has been changed, so the way back can be offered.
	Cropped bool
	// ShownHeight is how tall the picture is drawn at the fixed preview width.
	// The click arrives in pixels of that drawing and has to become a
	// percentage, and only the server knows what it drew.
	ShownHeight int
	// PreviewWidth is that fixed width, so the template and the handler cannot
	// disagree about it.
	PreviewWidth int
	// Locked is a file in use, looked at by somebody without the publishing
	// right: the screen shows the picture and the sentence, and no form,
	// because the save would be refused.
	Locked bool
}

// previewWidth is how wide the crop screen draws the picture.
//
// Fixed rather than fluid, and the stylesheet must not scale it: the click
// comes back in pixels of the rendered image, so the declared width has to be
// the rendered width. It was 640 with a max-width of 100% next to it, which
// meant a click at 16 percent arrived as 13 — wrong in a way nothing on screen
// shows, and only noticeable when a crop sits slightly off.
//
// 480 fits the column it sits in on an ordinary screen. Where it does not, the
// picture scrolls sideways rather than shrinking.
const previewWidth = 480

// HandleMediaCrop shows the crop screen.
func (h *Handler) HandleMediaCrop(w http.ResponseWriter, r *http.Request) error {
	websiteID, _, m, ok, err := h.lookupMedia(w, r)
	if err != nil || !ok {
		return err
	}

	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}

	data := cropData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Crop – %s", m.OriginalName)),
		WebsiteID:  websiteID,
		Media:      m,
		Ratios:     media.Ratios,
		Croppable:  media.CanMakeVariants(m.MimeType),
		Cropped:    h.hasOriginal(websiteID, m.Filename),
		Locked:     h.mediaLocked(r, m),
	}
	data.PreviewWidth = previewWidth
	if m.Width > 0 && m.Height > 0 {
		data.ShownHeight = m.Height * previewWidth / m.Width
	}
	data.ActiveNav = "media"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "media_crop", data)
}

// HandleMediaCropSave applies a crop, or puts the upload back.
func (h *Handler) HandleMediaCropSave(w http.ResponseWriter, r *http.Request) error {
	websiteID, mediaID, m, ok, err := h.lookupMedia(w, r)
	if err != nil || !ok {
		return err
	}
	back := fmt.Sprintf("/admin/websites/%d/media/%d/zuschnitt", websiteID, mediaID)
	// Crop, focus click and "put the original back" all arrive here, so one
	// question in front of the form covers the three. Not in cropMedia
	// or restoreOriginal: the MCP tools share those and answer as before.
	if h.refuseMediaLocked(w, r, m, back) {
		return nil
	}
	if err := r.ParseForm(); err != nil {
		return err
	}

	if r.FormValue("zuruecksetzen") != "" {
		return h.restoreMedia(w, r, websiteID, mediaID, m, back)
	}
	width, height, err := h.cropMedia(r.Context(), websiteID, m, cropFromForm(r, m))
	switch {
	case errors.Is(err, media.ErrNotCroppable):
		web.SetFlashError(h.sm, r.Context(), "This format cannot be cropped.")
		return h.redirect(w, r, back)
	case errors.Is(err, media.ErrTooManyPixels):
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "The image is too large to crop (limit: %d megapixels).", h.cfg.MaxMegapixels))
		return h.redirect(w, r, back)
	case err != nil:
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), web.Titlef(r,
		"Cropped to %d × %d pixels. The original is kept.", width, height))
	return h.redirect(w, r, back)
}

// cropMedia applies a crop to the served file, records it and rebuilds the
// scaled copies — the crop screen's save, and an AI key's, as one function.
// It answers media.ErrNotCroppable for a format the pipeline cannot decode and
// media.ErrTooManyPixels for a picture beyond the installation's limit.
func (h *Handler) cropMedia(ctx context.Context, websiteID int64, m *media.Media, crop media.Crop) (int, int, error) {
	if !media.CanMakeVariants(m.MimeType) {
		return 0, 0, media.ErrNotCroppable
	}
	crop = crop.Normalise()
	dir := media.WebsiteDir(h.cfg.DataDir, websiteID)
	width, height, err := media.ApplyCrop(dir, m.Filename, m.MimeType, crop, h.cfg.MaxMegapixels)
	if err != nil {
		return 0, 0, err
	}
	// The row says what the served file is. ApplyCrop writes PNG for a WebP
	// source (the result may be transparent), and the serve route announces the
	// row's type under nosniff, so without this a browser is told WebP and
	// handed PNG. The type, the size and the version change in one UPDATE.
	m.MimeType = h.servedType(dir, m)
	if err := h.mediaStore.SaveCrop(ctx, m.ID, crop, m.MimeType, width, height); err != nil {
		return 0, 0, err
	}
	h.rebuildVariants(ctx, m, dir, width, height)
	return width, height, nil
}

// cropFromForm reads the chosen frame.
//
// The click on the picture wins over the number fields when there is one: it is
// the more recent act, and it is the one that felt like pointing at the subject.
// The browser sends it as "fokus.x" and "fokus.y" in pixels of the displayed
// picture, so it has to be turned back into a percentage using the width the
// form states it was drawn at.
func cropFromForm(r *http.Request, m *media.Media) media.Crop {
	c := media.Crop{
		Ratio:    r.FormValue("form"),
		Zoom:     atoiOr(r.FormValue("naehe"), 100),
		Rotation: atoiOr(r.FormValue("drehung"), 0),
		FocusX:   atoiOr(r.FormValue("fokus_x"), m.Crop.FocusX),
		FocusY:   atoiOr(r.FormValue("fokus_y"), m.Crop.FocusY),
	}
	shownW := atoiOr(r.FormValue("gezeigt_breite"), 0)
	shownH := atoiOr(r.FormValue("gezeigt_hoehe"), 0)
	clickX, hasX := r.Form["fokus.x"]
	clickY, hasY := r.Form["fokus.y"]
	if hasX && hasY && shownW > 0 && shownH > 0 {
		// 0,0 is what a keyboard press on the image button sends, and it is
		// indistinguishable from a click on the very corner. Taking it would
		// move somebody's subject to the top left because they pressed Enter,
		// so the number fields keep their value in that one case.
		x, y := atoiOr(clickX[0], -1), atoiOr(clickY[0], -1)
		if x > 0 || y > 0 {
			c.FocusX = x * 100 / shownW
			c.FocusY = y * 100 / shownH
		}
	}
	return c.Normalise()
}

// restoreMedia puts the uploaded picture back.
func (h *Handler) restoreMedia(w http.ResponseWriter, r *http.Request, websiteID, mediaID int64, m *media.Media, back string) error {
	if err := h.restoreOriginal(r.Context(), websiteID, m); err != nil {
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "The uploaded image is back.")
	return h.redirect(w, r, back)
}

// restoreOriginal undoes every crop of a picture, for the screen and for an AI
// key alike.
func (h *Handler) restoreOriginal(ctx context.Context, websiteID int64, m *media.Media) error {
	dir := media.WebsiteDir(h.cfg.DataDir, websiteID)
	width, height, err := media.RestoreOriginal(dir, m.Filename)
	if err != nil {
		return err
	}
	// The focus point survives: it says where the subject is, which is still
	// true of the uncropped picture and is what a theme uses to frame it.
	// The restored bytes are the upload's, so the type is theirs again.
	m.MimeType = h.servedType(dir, m)
	if err := h.mediaStore.SaveCrop(ctx, m.ID,
		media.Crop{FocusX: m.Crop.FocusX, FocusY: m.Crop.FocusY}, m.MimeType, width, height); err != nil {
		return err
	}
	h.rebuildVariants(ctx, m, dir, width, height)
	return nil
}

// servedType is the media type of the file now on disk. When it cannot be read,
// or is not a picture the pipeline handles, the row keeps its type: the crop
// itself succeeded and a warning is all that is owed.
func (h *Handler) servedType(dir string, m *media.Media) string {
	t, err := media.SniffType(filepath.Join(dir, m.Filename))
	if err != nil {
		slog.Warn("could not sniff the type after crop", "err", err, "media", m.ID)
		return m.MimeType
	}
	if !media.CanMakeVariants(t) {
		slog.Warn("cropped file has an unexpected type", "type", t, "media", m.ID)
		return m.MimeType
	}
	return t
}

// rebuildVariants regenerates the scaled copies after the served file changed.
//
// Without this the srcset would keep offering copies of the picture as it was
// before the crop — a browser would pick one and show the old framing, which is
// the sort of thing that looks like the crop simply did not work.
func (h *Handler) rebuildVariants(ctx context.Context, m *media.Media, dir string, width, height int) {
	if !media.CanMakeVariants(m.MimeType) {
		return
	}
	variants, err := media.MakeVariantsThrottled(
		filepath.Join(dir, m.Filename), dir, m.Filename, m.MimeType, h.cfg.MaxMegapixels)
	if err != nil {
		slog.Warn("could not rebuild variants after crop", "err", err, "media", m.ID)
		return
	}
	if err := h.mediaStore.SaveVariants(ctx, dir, m.ID, width, height, variants); err != nil {
		slog.Error("could not store variants after crop", "err", err, "media", m.ID)
	}
}

// hasOriginal reports whether an untouched copy of the upload is on disk.
func (h *Handler) hasOriginal(websiteID int64, filename string) bool {
	return media.HasOriginal(media.WebsiteDir(h.cfg.DataDir, websiteID), filename)
}
