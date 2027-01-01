// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// accountLinkData shows a freshly issued one-time link.
//
// It is shown exactly once. The secret is not stored, so there is no second
// screen that could show it again — which is the point.
type accountLinkData struct {
	web.LayoutData
	User    *user.User
	URL     string
	Expires time.Time
	Purpose string
	// Sent says whether the link also went out by mail. The link is shown on
	// screen either way: mail can be misconfigured, delayed or filtered, and an
	// admin who is told "sent" and then waits for something that never arrives
	// has no way forward.
	Sent bool
	// SendError is why the mail could not even be queued, if that happened.
	SendError string
}

// setPasswordData is the public form behind an invite or reset link.
type setPasswordData struct {
	web.LayoutData
	web.FormState
	Token   string
	Purpose string
	Email   string
}

// HandleUserLink issues an invitation or reset link for a user.
//
// The link is always shown on screen, whether or not it was also mailed. Mail
// is the convenience, not the mechanism: a server with no mail set up must
// still be able to invite someone, and an admin who was told "sent" and then
// waits for a message that a spam filter ate needs a way forward that does not
// involve reading server logs.
func (h *Handler) HandleUserLink(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	purpose := r.FormValue("purpose")
	if purpose != user.PurposeInvite {
		purpose = user.PurposeReset
	}

	u, err := h.users.GetByID(r.Context(), id)
	// GetByID answers an unknown id with nil and no error; ErrNotFound is kept
	// for the day it does not.
	if errors.Is(err, user.ErrNotFound) || (err == nil && u == nil) {
		http.NotFound(w, r)
		return nil
	}
	if err != nil {
		return err
	}

	link, err := h.issueAccessLink(r.Context(), r.Host, i18n.Lang(r.Context()), u, purpose)
	if err != nil {
		return err
	}
	data := accountLinkData{
		LayoutData: web.NewLayoutData(r, h.sm, "Access link"),
		User:       u,
		URL:        link.URL,
		Expires:    link.Expires,
		Purpose:    purpose,
		Sent:       link.Sent,
		SendError:  link.SendError,
	}
	data.ActiveNav = "users"
	return web.RenderAdmin(w, h.templates, r, "user_link", data)
}

// accessLink is a freshly issued one-time link and what became of its mail.
type accessLink struct {
	URL     string
	Expires time.Time
	// Sent says the mail was queued; SendError why it could not be.
	Sent      bool
	SendError string
}

// issueAccessLink makes an invitation or reset link for an account, ends the
// account's sessions for a reset, and queues the mail when mail is set up.
//
// Shared by the screen and by the AI tools, so that a link issued through
// either is the same link with the same consequences. host is the address the
// admin is reached at and lang the language the mail is written in — the
// screen passes its request's, a tool the ones it was given.
func (h *Handler) issueAccessLink(ctx context.Context, host, lang string, u *user.User, purpose string) (accessLink, error) {
	secret, expires, err := h.users.IssueToken(ctx, u.ID, purpose)
	if err != nil {
		return accessLink{}, err
	}
	// A reset means the current password is no longer trusted, so any session
	// still holding it goes too.
	if purpose == user.PurposeReset {
		if err := auth.DestroyUserSessions(ctx, h.sm, u.ID, ""); err != nil {
			slog.Error("destroy sessions after issuing a reset link", "err", err, "user_id", u.ID)
		}
	}

	path := "/admin/reset/"
	if purpose == user.PurposeInvite {
		path = "/admin/activate/"
	}
	out := accessLink{URL: h.absoluteAdminURL(host, path+secret), Expires: expires}
	if h.mail.Enabled() {
		// Queued, not sent: an SMTP server that takes twenty seconds to answer
		// would be twenty seconds the admin stares at a spinner, and one that
		// is down would turn issuing a link into an error page.
		if err := h.mail.Enqueue(ctx, 0, accessMail(lang, u, out.URL, expires, purpose)); err != nil {
			out.SendError = err.Error()
			slog.Error("cannot queue access mail", "err", err, "user_id", u.ID)
		} else {
			out.Sent = true
		}
	}
	return out, nil
}

// absoluteAdminURL builds the link an admin copies out of the screen.
//
// The host comes from the request because this is the address the admin is
// already looking at, and the scheme from configuration for the same reason the
// sitemap uses it: a forwarded header must not decide what gets handed to a
// colleague.
func (h *Handler) absoluteAdminURL(host, path string) string {
	scheme := "http"
	if h.cfg != nil && h.cfg.Secure {
		scheme = "https"
	}
	return scheme + "://" + host + path
}

// HandleSetPassword serves and accepts the form behind an invite or reset link.
//
// It lives on the public admin mux — someone following a reset link is by
// definition not logged in. It is rate-limited on the same throttle as the login
// form, because it is a second place where a secret can be guessed.
func (h *Handler) HandleSetPassword(purpose string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		token := r.PathValue("token")

		u, err := h.users.RedeemToken(r.Context(), token, purpose)
		if errors.Is(err, user.ErrTokenInvalid) || errors.Is(err, user.ErrNotFound) {
			return h.invalidLink(w, r)
		}
		if err != nil {
			return err
		}

		data := setPasswordData{
			LayoutData: web.NewLayoutData(r, h.sm, linkTitle(purpose)),
			FormState:  web.NewFormState(),
			Token:      token,
			Purpose:    purpose,
			Email:      u.Email,
		}

		if r.Method != http.MethodPost {
			return web.RenderAdmin(w, h.templates, r, "set_password", data)
		}

		if err := r.ParseForm(); err != nil {
			return err
		}
		password := r.FormValue("password")
		if len(password) < 8 {
			data.Errors.Add("password", "The password must be at least 8 characters long.")
		}
		if password != r.FormValue("password_confirm") {
			data.Errors.Add("password_confirm", "The passwords do not match.")
		}
		if data.Errors.Any() {
			return web.RenderFormError(w, h.templates, r, "set_password", data)
		}

		// The link is used up and the password written in one step, the link
		// first: of several submissions at once only the one that gets the link
		// writes a password, and a failed write leaves the link usable.
		err = h.users.SetPasswordWithToken(r.Context(), token, purpose, password)
		if errors.Is(err, user.ErrTokenInvalid) || errors.Is(err, user.ErrNotFound) {
			return h.invalidLink(w, r)
		}
		if err != nil {
			return err
		}
		// Whoever was logged in with the old password is logged out.
		if err := h.leaveOwnSession(r, u.ID); err != nil {
			return err
		}
		if err := auth.DestroyUserSessions(r.Context(), h.sm, u.ID, ""); err != nil {
			slog.Error("destroy sessions after password change", "err", err, "user_id", u.ID)
		}

		web.SetFlashSuccess(h.sm, r.Context(), "Password set. Please sign in now.")
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
}

// leaveOwnSession gives this browser a fresh session before all sessions of
// the account id are ended, if its own session is one of them. A message set
// afterwards would otherwise go into an ended session and never be shown.
func (h *Handler) leaveOwnSession(r *http.Request, id int64) error {
	ctx := r.Context()
	if h.sm.GetInt64(ctx, auth.SessionKeyUserID) != id && h.sm.GetInt64(ctx, auth.SessionKeyPendingUserID) != id {
		return nil
	}
	if err := h.sm.Destroy(ctx); err != nil && !errors.Is(err, auth.ErrSessionEnded) {
		return err
	}
	return nil
}

// linkTitle is the heading of the screen behind an invite or a reset link.
//
// i18n.N and not a bare literal. NewLayoutData translates the title it is
// given, but the collector reads CALL SITES and this one hands it a function
// call — so both sentences were invisible to the gate, which reported neither
// open nor orphaned about them, and both were still German on a program whose
// source language has been English since v2.0. Marking them here is what puts
// them in the catalogue; the translation happens where the title is used.
func linkTitle(purpose string) string {
	if purpose == user.PurposeInvite {
		return i18n.N("Set up access")
	}
	return i18n.N("Set a new password")
}

// invalidLink answers every bad token the same way.
//
// Unknown, expired and already used are not distinguished: saying which applies
// would tell a stranger whether the token ever existed.
func (h *Handler) invalidLink(w http.ResponseWriter, r *http.Request) error {
	data := setPasswordData{
		LayoutData: web.NewLayoutData(r, h.sm, "Link not valid"),
		FormState:  web.NewFormState(),
	}
	data.Conflict = web.T(r, "This link has expired or has already been used. Please ask for a new one.")
	return web.RenderAdminStatus(w, h.templates, r, "set_password", data, http.StatusGone)
}

// HandleUserSessions lists the active sessions of a user and can end them.
func (h *Handler) HandleUserSessions(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	if err := h.leaveOwnSession(r, id); err != nil {
		return err
	}
	if err := auth.DestroyUserSessions(r.Context(), h.sm, id, ""); err != nil {
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "All sessions of this user have been ended")
	return h.redirect(w, r, fmt.Sprintf("/admin/users/%d/edit", id))
}

// accessMail is the invitation or reset message.
//
// Plain text with the link on a line of its own, so every mail client makes it
// clickable and none of them has to be trusted with markup. It deliberately
// says what the link does and when it stops working: a message that says only
// "click here" is indistinguishable from the phishing it will be mistaken for.
//
// The language is the INVITING person's, not the invited one's, and that is the
// only honest choice: somebody who has never signed in has told this server no
// language, and guessing one from an e-mail address would be worse than
// following the person who is looking at the screen right now.
func accessMail(lang string, u *user.User, link string, expires time.Time, purpose string) mail.Message {
	name := u.Name
	if name == "" {
		name = u.Email
	}
	if purpose == user.PurposeInvite {
		return mail.Message{
			To:      u.Email,
			Subject: i18n.Tf(lang, "Your access to %s", branding.ProductName),
			Body:    i18n.Tf(lang, "Hello %s\n\nan account for the admin has been created for you. The following link is where you set your password:\n\n%s\n\nThe link is valid until %s and can be used only once.\nAfter that you sign in normally with your e-mail address.\n\nIf this means nothing to you, simply ignore this message — without the link nothing happens.\n", name, link, expires.Format("02.01.2006 15:04")+" UTC"),
		}
	}
	return mail.Message{
		To:      u.Email,
		Subject: i18n.T(lang, "Reset your password"),
		Body:    i18n.Tf(lang, "Hello %s\n\na link to reset the password has been created for your account:\n\n%s\n\nThe link is valid until %s and can be used only once.\nEvery open session of your account has already been ended.\n\nIf you did not ask for this, tell whoever looks after the server — somebody with access to the admin created this link.\n", name, link, expires.Format("02.01.2006 15:04")+" UTC"),
	}
}
