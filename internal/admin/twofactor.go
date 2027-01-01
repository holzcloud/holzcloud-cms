// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/totp"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// twoFactorVerifyData is the code prompt shown between password and admin.
type twoFactorVerifyData struct {
	web.LayoutData
	// Recovery switches the form to the printed-code field.
	Recovery bool
}

// twoFactorSetupData is the enrolment screen.
type twoFactorSetupData struct {
	web.LayoutData
	// SecretGrouped is the shared secret in blocks of four, for typing it in
	// when the camera will not cooperate.
	SecretGrouped string
	URI           string
	// QR is the inline SVG the app's camera reads.
	QR template.HTML
	// Required says the account cannot skip this.
	Required bool
	Error    string
}

// twoFactorCodesData shows the recovery codes exactly once.
type twoFactorCodesData struct {
	web.LayoutData
	Codes []string
	// Fresh distinguishes "you just switched it on" from "you asked for a new
	// list", which need different words.
	Fresh bool
}

// TwoFactorStatusData is the account screen's section.
type TwoFactorStatusData struct {
	Enabled      bool
	Required     bool
	RecoveryLeft int
}

// viaSSO reports how this session was established. One reader per screen, one
// writer in forwardauth.go — the fact is recorded once and never re-derived
// from a header, because the headers are gone by the time any handler runs.
func (h *Handler) viaSSO(r *http.Request) bool {
	// The switch belongs to the question. The sign-out asked it and these
	// readers did not, so a session carrying the mark across switching single
	// sign-on off stayed exempt from the second factor and could remove it.
	return h.cfg != nil && h.cfg.SSOEnabled && h.sm.GetBool(r.Context(), auth.SessionKeyViaSSO)
}

// HandleTwoFactorVerify asks a half-authenticated session for its code.
func (h *Handler) HandleTwoFactorVerify(w http.ResponseWriter, r *http.Request) error {
	pending := h.sm.GetInt64(r.Context(), auth.SessionKeyPendingUserID)
	if pending == 0 {
		// Nothing to verify: either already signed in or never started.
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}

	recovery := r.URL.Query().Get("wiederherstellung") != ""
	if r.Method != http.MethodPost {
		data := twoFactorVerifyData{
			LayoutData: web.NewLayoutData(r, h.sm, "Two-step verification"),
			Recovery:   recovery,
		}
		return web.RenderAdmin(w, h.templates, r, "two_factor_verify", data)
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	// The wrong codes of this pending sign-in are counted on the server, under
	// the nonce the password step minted, and reserved before the code is
	// looked at: parallel requests in one session cannot each see a count
	// below three. A session without a nonce was made pending by an
	// older version; it starts again at the password.
	nonce := h.sm.GetString(r.Context(), auth.SessionKeyPendingNonce)
	if nonce == "" {
		auth.EndPendingSignIn(r.Context(), h.sm)
		if lost, err := h.renewSession(w, r); lost || err != nil {
			return err
		}
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	pendingAttempt, _ := h.loginThrottle.PendingSignIn().Reserve("", nonce)
	if pendingAttempt == nil {
		return h.endPendingSignIn(w, r)
	}
	// Given back unless settled below, like every reservation.
	defer pendingAttempt.Refund()

	// Its own budget, low per account: six digits are a small enough space that
	// unlimited guessing would walk through them in an afternoon, and whoever is
	// guessing them already holds the password. Reserved before the code is
	// looked at, so a parallel burst cannot pass the limit. Recovery codes count
	// on the same key as the digits: they are guessed at the same place.
	//
	// The account is the pending id, which the session already holds: no
	// lookup that could fail and leave the account's budget out, and no key
	// that a changed e-mail address would start afresh.
	client, _ := h.clientIP.ThrottleKey(r)
	attempt, _ := h.loginThrottle.SecondFactor().Reserve(client, strconv.FormatInt(pending, 10))
	if attempt == nil {
		web.SetFlashError(h.sm, r.Context(),
			"Too many failed attempts. Please wait a moment.")
		http.Redirect(w, r, verifyPathFor(recovery), http.StatusSeeOther)
		return nil
	}
	// A reservation that is not settled (a database error, a cancelled request)
	// is given back: it was not a guess.
	defer attempt.Refund()

	submitted := strings.TrimSpace(r.FormValue("code"))
	var err error
	if recovery {
		err = h.users.UseRecoveryCode(r.Context(), pending, submitted)
	} else {
		err = h.users.VerifyCode(r.Context(), pending, submitted)
	}
	if err != nil {
		if !errors.Is(err, user.ErrBadCode) && !errors.Is(err, user.ErrNoSecondFactor) {
			return err
		}
		attempt.Fail()
		pendingAttempt.Fail()
		// The count was taken when this code was reserved, so the code that
		// fills it ends the sign-in, and so does every one sent beside it.
		if h.loginThrottle.PendingSignIn().RetryAfter("", nonce) > 0 {
			return h.endPendingSignIn(w, r)
		}
		web.SetFlashError(h.sm, r.Context(), "That code is not right.")
		http.Redirect(w, r, verifyPathFor(recovery), http.StatusSeeOther)
		return nil
	}

	// This pending sign-in is over; its count goes with it.
	pendingAttempt.Succeed()
	// The account's key is cleared and this attempt's own client reservation is
	// given back; the client's earlier failures stand.
	attempt.Succeed()

	role, email, err := h.roleAndEmail(r, pending)
	if err != nil {
		return err
	}
	// A second rotation: the session that carried the pending id must not be
	// the session that ends up signed in.
	if lost, err := h.renewSession(w, r); lost || err != nil {
		return err
	}
	h.completeLogin(r, pending, role, email)

	if recovery {
		// Using one up is worth saying out loud — the whole point is that the
		// list runs out.
		web.SetFlashSuccess(h.sm, r.Context(),
			"Recovery code used up. Check under “My account” how many are left.")
	}
	http.Redirect(w, r, auth.PopReturn(h.sm, r.Context()), http.StatusSeeOther)
	return nil
}

// endPendingSignIn sends a pending sign-in with too many wrong codes back to
// the password. The token is renewed so the session that carried the pending
// id is not the one that goes on.
func (h *Handler) endPendingSignIn(w http.ResponseWriter, r *http.Request) error {
	auth.EndPendingSignIn(r.Context(), h.sm)
	if lost, err := h.renewSession(w, r); lost || err != nil {
		return err
	}
	web.SetFlashError(h.sm, r.Context(), "Too many wrong codes. Please sign in again.")
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
	return nil
}

func verifyPathFor(recovery bool) string {
	if recovery {
		return auth.VerifyPath + "?wiederherstellung=1"
	}
	return auth.VerifyPath
}

// HandleTwoFactorSetup enrols an authenticator.
func (h *Handler) HandleTwoFactorSetup(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	role, email, err := h.roleAndEmail(r, *userID)
	if err != nil {
		return err
	}

	if r.Method == http.MethodPost {
		// Activating a device hands the second step of the account to whoever
		// holds that device, so it asks for the password first.
		if !h.secondFactorChangeAllowed(w, r, *userID) {
			return nil
		}
		return h.confirmTwoFactor(w, r, *userID, role, email)
	}

	// Showing a device's secret is the first half of tying the account to that
	// device, the first one as much as a later one, so it asks for the password
	// before anything is written or shown. The one exception is decided in
	// secondFactorChangeAllowed.
	if !h.secondFactorChangeAllowed(w, r, *userID) {
		return nil
	}

	// The same secret across reloads and mistyped codes. A new one per visit
	// would invalidate the QR code that was already scanned and then reject the
	// app's correct answer, with nothing on screen to say why.
	secret, err := h.users.EnsurePendingSecret(r.Context(), *userID)
	if err != nil {
		return err
	}
	uri := totp.URI(secret, email, h.issuerName(r))

	data := twoFactorSetupData{
		LayoutData:    web.NewLayoutData(r, h.sm, "Set up two-step verification"),
		SecretGrouped: totp.FormatSecret(secret),
		URI:           uri,
		QR:            qrOrNothing(r, uri),
		Required:      auth.MustHaveSecondFactor(role, h.viaIdentityProvider(r)),
	}
	data.ActiveNav = "account"
	return web.RenderAdmin(w, h.templates, r, "two_factor_setup", data)
}

// confirmTwoFactor checks the first code and shows the recovery codes.
func (h *Handler) confirmTwoFactor(w http.ResponseWriter, r *http.Request, userID int64, role, email string) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	codes, err := h.users.ConfirmTwoFactor(r.Context(), userID, r.FormValue("code"))
	if err != nil {
		if !errors.Is(err, user.ErrBadCode) && !errors.Is(err, user.ErrNoSecondFactor) {
			return err
		}
		// The secret has to be shown again with the error, or the only way
		// back is to start over and rescan.
		tf, lookupErr := h.users.GetTwoFactor(r.Context(), userID)
		if lookupErr != nil || tf == nil || tf.PendingSecret == "" {
			web.SetFlashError(h.sm, r.Context(), "The setup has expired. Please start again.")
			return h.redirect(w, r, auth.SetupPath)
		}
		retryURI := totp.URI(tf.PendingSecret, email, h.issuerName(r))
		data := twoFactorSetupData{
			LayoutData:    web.NewLayoutData(r, h.sm, "Set up two-step verification"),
			SecretGrouped: totp.FormatSecret(tf.PendingSecret),
			URI:           retryURI,
			QR:            qrOrNothing(r, retryURI),
			Required:      auth.MustHaveSecondFactor(role, h.viaIdentityProvider(r)),
			Error:         web.T(r, "The code is wrong. Check that the device's clock is right."),
		}
		data.ActiveNav = "account"
		return web.RenderFormError(w, h.templates, r, "two_factor_setup", data)
	}

	slog.Info("two factor enabled", "user_id", userID)
	return h.showRecoveryCodes(w, r, codes, true)
}

// secondFactorChangeAllowed asks for the password before a second factor is set
// up or replaced, and reports whether the caller may go on. When it returns
// false the answer is already written.
//
// Replacing a confirmed factor from an unattended session moves the account to
// somebody else's phone. Setting up the first one from such a session is no
// better: the account then asks for a code only the passer-by can give. So both
// ask, and the forced setup of a new administrator goes through the
// confirmation screen and comes back (auth.RequireSecondFactor lets that screen
// through).
//
// One exception, for an account without a confirmed factor that exists only
// through single sign-on, in a session made through the identity provider:
// nobody knows its password, so the question could not be answered. Both halves
// are needed. A password session proves somebody knows a password, and an
// account linked by hand has one.
func (h *Handler) secondFactorChangeAllowed(w http.ResponseWriter, r *http.Request, userID int64) bool {
	tf, err := h.users.GetTwoFactor(r.Context(), userID)
	if err != nil {
		// A lookup that fails tells nothing about a confirmed factor, and the
		// write that follows need not fail with it: the recovery codes the
		// lookup counts live in another table than the pending secret. So it
		// fails closed, as the rights lookup does.
		slog.Error("two-factor lookup failed; asking for the password", "user_id", userID, "err", err)
		return auth.EnsureFreshPassword(h.sm, w, r)
	}
	if (tf == nil || !tf.Enabled()) && h.viaIdentityProvider(r) {
		only, err := h.users.SSOOnly(r.Context(), userID)
		if err != nil {
			slog.Error("single sign-on lookup failed; asking for the password", "user_id", userID, "err", err)
		} else if only {
			return true
		}
	}
	return auth.EnsureFreshPassword(h.sm, w, r)
}

// HandleTwoFactorRestart begins enrolling a new device.
//
// A POST rather than a link, because it writes: the pending secret is replaced,
// and a GET that changes state is one a browser may repeat on its own.
func (h *Handler) HandleTwoFactorRestart(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	// This is the one path that throws the old enrolment away, so a device that
	// was set up half-way — or a QR code shown on a screen someone else can
	// still see — can be replaced deliberately rather than by accident.
	if !h.secondFactorChangeAllowed(w, r, *userID) {
		return nil
	}
	if _, err := h.users.BeginTwoFactor(r.Context(), *userID); err != nil {
		return err
	}
	return h.redirect(w, r, auth.SetupPath)
}

// HandleRecoveryCodes issues a fresh list.
func (h *Handler) HandleRecoveryCodes(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	tf, err := h.users.GetTwoFactor(r.Context(), *userID)
	if err != nil {
		return err
	}
	if tf == nil || !tf.Enabled() {
		return h.redirect(w, r, auth.SetupPath)
	}

	codes, err := h.users.RegenerateRecoveryCodes(r.Context(), *userID)
	if err != nil {
		return err
	}
	return h.showRecoveryCodes(w, r, codes, false)
}

func (h *Handler) showRecoveryCodes(w http.ResponseWriter, r *http.Request, codes []string, fresh bool) error {
	data := twoFactorCodesData{
		LayoutData: web.NewLayoutData(r, h.sm, "Recovery codes"),
		Codes:      codes,
		Fresh:      fresh,
	}
	data.ActiveNav = "account"
	return web.RenderAdmin(w, h.templates, r, "two_factor_codes", data)
}

// HandleTwoFactorDisable switches the second factor off.
//
// Refused for an account that is required to have one: turning it off from
// inside a signed-in session would make the requirement decorative, since a
// stolen session could simply switch it off and stay.
func (h *Handler) HandleTwoFactorDisable(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	role, _, err := h.roleAndEmail(r, *userID)
	if err != nil {
		return err
	}
	if auth.MustHaveSecondFactor(role, h.viaIdentityProvider(r)) {
		// One literal and not three joined with +: the collector reads only a
		// literal at this argument, and a refusal it cannot see is a refusal
		// every administration reads in German.
		web.SetFlashError(h.sm, r.Context(),
			"For administrators two-step verification is compulsory. If the device is lost, a recovery code helps, or “holzcloud user 2fa disable” on the server.")
		return h.redirect(w, r, "/admin/konto")
	}

	if err := h.users.DisableTwoFactor(r.Context(), *userID); err != nil {
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "Two-step verification switched off")
	return h.redirect(w, r, "/admin/konto")
}

// qrOrNothing renders the QR code, falling back to no image.
//
// A failure here must not block the setup: the secret is printed beside it and
// can be typed in by hand, which is the same path someone with a broken camera
// takes anyway.
func qrOrNothing(r *http.Request, uri string) template.HTML {
	svg, err := totp.QRCode(uri, web.T(r, "QR code for the authenticator app"))
	if err != nil {
		slog.Error("render totp qr code", "err", err)
		return ""
	}
	return svg
}

// roleAndEmail reads the two account fields the second-factor screens need.
func (h *Handler) roleAndEmail(r *http.Request, userID int64) (role, email string, err error) {
	err = h.db.Read.QueryRowContext(r.Context(),
		`SELECT role, email FROM users WHERE id = $1`, userID).Scan(&role, &email)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	return role, email, err
}

// issuerName is what the authenticator app lists the account under.
//
// The host, so someone administering three holzcloud-CMS sites sees three distinct
// entries rather than three lines all reading "holzcloud-CMS".
func (h *Handler) issuerName(r *http.Request) string {
	host := r.Host
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		return branding.ProductName
	}
	return branding.ProductName + " (" + host + ")"
}

// NewSecondFactorLookup adapts the users table to the enforcement middleware.
//
// One query rather than two calls into the store: this runs on every admin
// request, and the middleware only needs to know the role and whether the
// account has confirmed an authenticator.
func NewSecondFactorLookup(database *db.DB) auth.SecondFactorLookup {
	return func(ctx context.Context, id int64) (auth.SecondFactorState, error) {
		var state auth.SecondFactorState
		var confirmed sql.NullString
		err := database.Read.QueryRowContext(ctx,
			`SELECT role, totp_confirmed_at FROM users WHERE id = $1`, id).
			Scan(&state.Role, &confirmed)
		if err == sql.ErrNoRows {
			return state, nil
		}
		if err != nil {
			return state, err
		}
		state.Enabled = confirmed.Valid
		return state, nil
	}
}

// accountData is the "my account" screen.
type accountData struct {
	web.LayoutData
	UserID int64
	Email  string
	Role   string
	TwoFactorStatusData
	// Languages are the languages this build can show the administration in.
	// It is a per-person setting: on the same website a German editor and an
	// English-speaking developer each get their own.
	Languages []i18n.Language
	// Chosen is the stored tag, empty when nobody has chosen and the browser
	// decides.
	Chosen string
	// ViaSSO says this session came through the identity provider. The screen
	// uses it to explain why nothing about a second factor is being asked of
	// this person — the same fact MustHaveSecondFactor decides, read from the
	// same session key, so what is shown and what is enforced cannot drift.
	ViaSSO bool
	// Name is the display name; Websites says what this account may enter.
	Name     string
	Websites string
	// Sessions are the places this person is signed in, current one first.
	Sessions []sessionView
}

// sessionView is one device on the account screen.
type sessionView struct {
	ID         string
	Device     string
	SignedInAt string
	Current    bool
}

// HandleAccount shows the signed-in account and its second factor.
//
// It exists because two-factor needs a home: a screen that says whether it is
// on, how many recovery codes are left, and where to go when the answer to
// either is wrong.
func (h *Handler) HandleAccount(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	role, email, err := h.roleAndEmail(r, *userID)
	if err != nil {
		return err
	}
	tf, err := h.users.GetTwoFactor(r.Context(), *userID)
	if err != nil {
		return err
	}

	data := accountData{
		LayoutData: web.NewLayoutData(r, h.sm, "My account"),
		UserID:     *userID,
		Email:      email,
		Role:       role,
		TwoFactorStatusData: TwoFactorStatusData{
			Required: auth.MustHaveSecondFactor(role, h.viaIdentityProvider(r)),
		},
		ViaSSO: h.viaIdentityProvider(r),
	}
	if tf != nil {
		data.Enabled = tf.Enabled()
		data.RecoveryLeft = tf.RecoveryLeft
	}
	data.Languages = i18n.Languages()
	if u, err := h.users.GetByID(r.Context(), *userID); err == nil && u != nil {
		data.Chosen = u.Locale
		data.Name = u.Name
	}
	data.Websites = h.accountWebsites(r, *userID, role)
	sessions, err := auth.ListUserSessions(r.Context(), h.sm, *userID, h.sm.Token(r.Context()))
	if err != nil {
		slog.Warn("list sessions", "err", err)
	}
	for _, s := range sessions {
		v := sessionView{ID: s.ID, Device: deviceLabel(r, s.Device), Current: s.Current}
		if !s.SignedInAt.IsZero() {
			v.SignedInAt = s.SignedInAt.Format("02.01.2006, 15:04")
		}
		data.Sessions = append(data.Sessions, v)
	}
	data.ActiveNav = "account"
	return web.RenderAdmin(w, h.templates, r, "account", data)
}

// HandleAccountLanguage stores the language this person reads the
// administration in.
//
// The empty value is kept rather than rejected: "let my browser decide" is a
// real answer, and it is the right one for somebody who works on two machines
// set up in different languages.
func (h *Handler) HandleAccountLanguage(w http.ResponseWriter, r *http.Request) error {
	userID := h.currentUserID(r)
	if userID == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return nil
	}
	if err := r.ParseForm(); err != nil {
		return err
	}
	chosen := i18n.Normalise(r.FormValue("sprache"))
	if chosen != "" && !i18n.Known(chosen) {
		web.SetFlashError(h.sm, r.Context(), "This build does not have that language")
		http.Redirect(w, r, "/admin/konto", http.StatusSeeOther)
		return nil
	}
	if err := h.users.SetLocale(r.Context(), *userID, chosen); err != nil {
		return err
	}

	// The confirmation is written in the language just chosen, not the one the
	// page was rendered in: it is read on the next screen, which will already
	// be in the new language.
	web.SetFlashSuccess(h.sm, i18n.WithLang(r.Context(), langOrBrowser(chosen, r)), "Language saved")
	http.Redirect(w, r, "/admin/konto", http.StatusSeeOther)
	return nil
}

// langOrBrowser resolves an empty choice the same way the middleware will on
// the next request.
func langOrBrowser(chosen string, r *http.Request) string {
	if chosen != "" {
		return chosen
	}
	return i18n.FromRequest(r)
}
