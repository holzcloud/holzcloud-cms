// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"net/http"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// mailStatusData is the outbox screen.
type mailStatusData struct {
	web.LayoutData
	Status mail.Status
	// OwnEmail is where the test message goes: the address of whoever is
	// looking at the screen. Not a field to type into — a form that could send
	// to any address is a form somebody will eventually use to send spam, and
	// the one person a test needs to reach is the one running the test.
	OwnEmail string
	// Own lists the websites that send through an account of their own.
	Own []mail.Own
}

// HandleMailStatus shows what the outbox is doing.
func (h *Handler) HandleMailStatus(w http.ResponseWriter, r *http.Request) error {
	st, err := h.mail.Status(r.Context())
	if err != nil {
		return err
	}
	own, err := h.mail.Accounts().List(r.Context())
	if err != nil {
		return err
	}
	data := mailStatusData{
		LayoutData: web.NewLayoutData(r, h.sm, "Email"),
		Status:     st,
		OwnEmail:   h.sm.GetString(r.Context(), auth.SessionKeyUserEmail),
		Own:        own,
	}
	data.ActiveNav = "mail"
	return web.RenderAdmin(w, h.templates, r, "mail_status", data)
}

// HandleMailTest queues a message to the person asking for it.
func (h *Handler) HandleMailTest(w http.ResponseWriter, r *http.Request) error {
	to := h.sm.GetString(r.Context(), auth.SessionKeyUserEmail)
	if to == "" {
		web.SetFlashError(h.sm, r.Context(), "No address is on file for your account.")
		return h.redirect(w, r, "/admin/mail")
	}
	if !h.mail.Enabled() {
		web.SetFlashError(h.sm, r.Context(),
			"No mail server is set up — set HOLZCLOUD_SMTP_HOST and HOLZCLOUD_SMTP_FROM.")
		return h.redirect(w, r, "/admin/mail")
	}

	err := h.mail.Enqueue(r.Context(), 0, testMail(i18n.Lang(r.Context()), to))
	if err != nil {
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "Queueing failed: %s", err))
		return h.redirect(w, r, "/admin/mail")
	}
	// Queued, not sent: the job picks it up within half a minute. Saying
	// "queued" rather than "sent" is the honest word — whether it arrives is
	// what the screen below reports afterwards.
	web.SetFlashSuccess(h.sm, r.Context(), web.Titlef(r, "Test message to %s queued. It goes out in the next few seconds.", to))
	return h.redirect(w, r, "/admin/mail")
}

// testMail is the message that proves sending works, in a given language. The
// screen and the AI tool send the same one.
func testMail(lang, to string) mail.Message {
	return mail.Message{
		To:      to,
		Subject: i18n.Tf(lang, "Test message from %s", branding.ProductName),
		Body:    i18n.Tf(lang, "This message confirms that sending is set up.\n\nSent on %s.\n\nIf it has arrived, then invitations, password links and notifications about new enquiries work too.\n", time.Now().UTC().Format("02.01.2006 15:04")+" UTC"),
	}
}

// HandleMailRetry puts everything that was given up on back in the queue.
func (h *Handler) HandleMailRetry(w http.ResponseWriter, r *http.Request) error {
	n, err := h.mail.Retry(r.Context())
	if err != nil {
		return err
	}
	if n == 0 {
		web.SetFlashSuccess(h.sm, r.Context(), "Nothing is waiting any more.")
	} else {
		web.SetFlashSuccess(h.sm, r.Context(),
			web.Titlef(r, "%d messages are being tried again.", n))
	}
	return h.redirect(w, r, "/admin/mail")
}
