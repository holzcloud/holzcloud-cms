// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"net/http"
	"time"

	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
)

// websiteLocation is the time zone a website's screens show times in. Times
// are stored in UTC; a list that printed them as stored was an hour off in
// Zurich in winter and two in summer, beside screens that convert. A website
// that cannot be read falls back to the default zone rather than failing the
// screen over a clock.
func (h *Handler) websiteLocation(r *http.Request, websiteID int64) *time.Location {
	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil || ws == nil {
		return tmpl.LoadLocation("")
	}
	return tmpl.LoadLocation(ws.TimeZone)
}
