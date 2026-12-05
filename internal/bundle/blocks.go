// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package bundle

import (
	"context"
	"strconv"

	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/field"
)

// Blocks in a bundle.
//
// A page built with the block editor used to arrive on the other side as plain
// text: the blocks were never written into the archive, and the plain text in
// the markdown column was all that survived. Everything here exists to close
// that — and the whole difficulty is one line long: a picture is stored as an
// id, and an id means nothing on the machine the bundle lands on. So it travels
// as a file name, the same way a page's preview image already did.

// exportBlocks turns a page's stored blocks into what the archive carries.
//
// A picture whose file is not in this export becomes an empty name rather than
// a number: a name that is not there can be reported on import, a number would
// silently point at somebody else's picture.
//
// A gallery's album is the same rule one level up, and albumNameBySlug is
// where the names are. A slug is not transferable: album.Store.Rename keeps it
// while the name changes, so the other machine derives a different slug from
// the name and a reference that travelled as a slug would point at nothing.
// A slug that names no album of this website is DROPPED rather than passed
// through, for exactly the reason export.go gives for a term's slug: the value
// would otherwise land on whatever the other machine happens to derive from
// it, and that is worse than landing on nothing.
func exportBlocks(blocks []block.Block, set block.Set, mediaByID map[int64]string,
	albumNameBySlug map[string]string) []Block {
	out := make([]Block, 0, len(blocks))
	for _, b := range blocks {
		e := Block{
			Type: b.Type, Markdown: b.Markdown,
			Media: mediaByID[b.MediaID], Poster: mediaByID[b.PosterID],
			Alt: b.Alt, Caption: b.Caption, Variant: b.Variant,
			Display: b.Display, Album: albumNameBySlug[b.AlbumSlug],
			Title: b.Title, Text: b.Text, Source: b.Source,
			LinkText: b.LinkText, LinkURL: b.LinkURL,
		}
		for _, it := range b.Items {
			e.Items = append(e.Items, BlockItem{
				Media: mediaByID[it.MediaID], Alt: it.Alt, Caption: it.Caption,
				Title: it.Title, Markdown: it.Markdown, LinkURL: it.LinkURL,
			})
		}
		if own, ok := set.OwnOf(b.Type); ok && len(b.Fields) > 0 {
			e.Fields = map[string]string{}
			for _, d := range own.Fields {
				value, filled := b.Fields[d.Key]
				if !filled {
					continue
				}
				// The same rule one level down: an own kind's picture field
				// holds an id too.
				if d.Kind == field.KindImage {
					e.Fields[d.Key] = mediaByID[parseID(value)]
					continue
				}
				e.Fields[d.Key] = value
			}
		}
		out = append(out, e)
	}
	return out
}

// importBlocks turns the archive's blocks back into what is stored, resolving
// every file name to the id it has on this machine.
//
// A name that is not in the media list resolves to zero — no picture — which is
// what a block whose file did not survive the journey should look like: the
// text around it stays, the image is gone, and the report says which file.
//
// A gallery's album is the same shape: the archive carries the album's name and
// what is stored is an address. The address is NOT derived here — it is looked
// up in albumSlugs, which importAlbums filled with the slug each album actually
// got when it was created on this machine. A name that is not in that map is
// dropped, and missingAlbum below is what says so on the report.
//
// Looked up rather than derived, and both halves of that are a fix:
//
// A name the archive declared is not the same thing as an album that exists.
// Create can fail — the archive can name two albums "Werkstatt 2025", and only
// one of them can be — and a map built from the MANIFEST answers "yes, that
// album is here" for the one that is not. Every gallery that pointed at the
// lost album then bound to the survivor and showed a stranger's photographs.
//
// And page.Slugify(name) here was a SECOND derivation of a key the album store
// makes exactly once, in Create — which internal/album's package comment
// forbids in as many words and internal/term/store.go warns about at length.
// The two disagreed for any name over album.MaxNameLength runes, because Create
// slugifies the NORMALISED name and this slugified the raw one. A manifest is a
// file anybody can edit, so that is reachable.
func importBlocks(blocks []Block, set block.Set, mediaByName map[string]int64,
	albumSlugs map[string]string) []block.Block {
	out := make([]block.Block, 0, len(blocks))
	for _, b := range blocks {
		n := block.Block{
			Type: b.Type, Markdown: b.Markdown,
			MediaID: mediaByName[b.Media], PosterID: mediaByName[b.Poster],
			Alt: b.Alt, Caption: b.Caption, Variant: b.Variant,
			Display: b.Display, AlbumSlug: albumSlugs[b.Album],
			Title: b.Title, Text: b.Text, Source: b.Source,
			LinkText: b.LinkText, LinkURL: b.LinkURL,
		}
		for _, it := range b.Items {
			n.Items = append(n.Items, block.Item{
				MediaID: mediaByName[it.Media], Alt: it.Alt, Caption: it.Caption,
				Title: it.Title, Markdown: it.Markdown, LinkURL: it.LinkURL,
			})
		}
		if own, ok := set.OwnOf(b.Type); ok && len(b.Fields) > 0 {
			n.Fields = map[string]string{}
			for _, d := range own.Fields {
				value, filled := b.Fields[d.Key]
				if !filled {
					continue
				}
				if d.Kind == field.KindImage {
					if id, ok := mediaByName[value]; ok {
						n.Fields[d.Key] = formatID(id)
					}
					continue
				}
				n.Fields[d.Key] = value
			}
		}
		out = append(out, n)
	}
	return out
}

// missingAlbum names the albums a page's blocks point at that this import does
// not have, the way missingMedia names a file that did not arrive.
//
// Without it the operator gets an empty gallery and nothing anywhere that says
// why — which is the same silence missingMedia exists to end.
//
// Measured against albumSlugs, which is what was CREATED, and not against the
// manifest, which is what was CLAIMED. That distinction is the whole of the
// report's usefulness here: an album the archive declared and that could not be
// made is exactly the case an operator has to hear about, and a check against
// the manifest is silent about precisely that one.
func missingAlbum(blocks []Block, albumSlugs map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, b := range blocks {
		if b.Album == "" || albumSlugs[b.Album] != "" || seen[b.Album] {
			continue
		}
		seen[b.Album] = true
		out = append(out, b.Album)
	}
	return out
}

// missingMedia names the files a page's blocks point at that the archive did
// not bring, so the report can say so instead of leaving grey boxes.
func missingMedia(blocks []Block, set block.Set, mediaByName map[string]int64) []string {
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		if _, ok := mediaByName[name]; ok {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, b := range blocks {
		add(b.Media)
		add(b.Poster)
		for _, it := range b.Items {
			add(it.Media)
		}
		// A field value is only a file name when its field is a picture. The
		// shape of the value is not enough to tell: "Next.js" and "AGPL-3.0"
		// both look like file names and are the values of a text field, and
		// reporting them as missing pictures put four lines of nonsense in
		// every import report of holzcloud.ch. So the kind decides.
		own, ok := set.OwnOf(b.Type)
		if !ok {
			continue
		}
		for _, d := range own.Fields {
			if d.Kind == field.KindImage {
				add(b.Fields[d.Key])
			}
		}
	}
	return out
}

// parseID and formatID keep the spelling of a number out of the two conversion
// functions above, where the point is which value becomes which.
func parseID(v string) int64 {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func formatID(id int64) string { return strconv.FormatInt(id, 10) }

// blockImages resolves media ids while an import re-renders a page's blocks.
//
// The website check is the same one the editor makes: the id has just been
// looked up in this import's own media list, but a bundle is a file anybody can
// edit, and a picture from another website must not appear on this one.
func blockImages(ctx context.Context, s Stores, websiteID int64) block.Lookup {
	cache := map[int64]block.Image{}
	return func(id int64) (block.Image, bool) {
		if id <= 0 || s.Media == nil {
			return block.Image{}, false
		}
		if img, ok := cache[id]; ok {
			return img, img.URL != ""
		}
		m, err := s.Media.GetByID(ctx, id)
		if err != nil || m == nil || m.WebsiteID != websiteID || !(m.IsImage() || m.IsVideo()) {
			cache[id] = block.Image{}
			return block.Image{}, false
		}
		img := block.Image{
			URL: m.URL(), Alt: m.AltText, Width: m.Width, Height: m.Height,
			Focus: m.FocusCSS(), Film: m.IsVideo(),
		}
		cache[id] = img
		return img, true
	}
}
