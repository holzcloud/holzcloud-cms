// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"io"
	"net/http"

	"github.com/holzcloud/holzcloud-cms/internal/changelog"
	"github.com/holzcloud/holzcloud-cms/internal/licenses"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// aboutData is Settings, About.
type aboutData struct {
	web.LayoutData
	// Commit is the commit the binary was built from, empty if not recorded.
	Commit string
	// Release is the changelog entry of the running version; IsRelease says
	// whether there is one. A dev build or a git-describe suffix has none.
	Release   changelog.Release
	IsRelease bool
	// Latest is the newest entry in the file, for the link to the whole list.
	Latest changelog.Release
}

// HandleAbout says which program runs here: name, version, stage, commit,
// licence and where the source is.
//
// No website is involved and no right is needed beyond being signed in, for the
// reason HandleChangelog gives. This is also where What's new can always be
// opened again, however long ago the automatic showing happened.
func (h *Handler) HandleAbout(w http.ResponseWriter, r *http.Request) error {
	data := aboutData{
		LayoutData: web.NewLayoutData(r, h.sm, "About"),
		Commit:     web.BuildCommit(),
	}
	data.ActiveNav = "about"
	data.Release, data.IsRelease = changelog.Find(data.Version)
	data.Latest, _ = changelog.Latest()
	return web.RenderAdmin(w, h.templates, r, "about", data)
}

// HandleAboutLicenses serves the licence texts of everything the program
// contains that others wrote.
//
// Plain text because it is a verbatim legal document: not translated, not
// reflowed, and the same bytes `holzcloud licenses` prints. No website is
// involved and no right is needed beyond being signed in, for the same reason
// as HandleAbout.
func (h *Handler) HandleAboutLicenses(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Named so a browser's "save as" produces something recognisable.
	w.Header().Set("Content-Disposition", `inline; filename="THIRD-PARTY-NOTICES.txt"`)
	_, err := io.WriteString(w, licenses.Text())
	return err
}
