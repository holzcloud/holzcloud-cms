// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// Signing an assistant in with OAuth.
//
// A key pasted into a config file is how a program on the operator's own
// machine connects. The hosted assistants — Claude in the browser and the app,
// ChatGPT — do not take a pasted key: they connect to an MCP server only
// through OAuth 2.1, as the MCP specification describes it. They find this
// server's endpoints under /.well-known, register themselves, send the operator
// to a page in the administration to agree, and exchange what comes back for a
// key.
//
// The key they get is a row in ai_tokens like any other. It has the scope the
// operator chose on the consent page, it appears on the key screen, and
// revoking it there ends the connection. OAuth adds a way to hand a key over;
// it adds no second kind of key and no second place that decides.
//
// What is implemented is the part those clients use and nothing more: dynamic
// registration (RFC 7591), the authorization code grant with PKCE (S256 only),
// refresh tokens that are replaced on every use, and the two metadata
// documents (RFC 8414, RFC 9728). No implicit grant, no password grant, no
// client credentials — each of those is a way to get a key without an
// administrator saying yes on a screen.

// The lifetimes of what OAuth hands out.
const (
	// AccessLifetime is how long a key from OAuth is valid before the client
	// must renew it. Short, because renewing costs the client nothing and a
	// copied key should be worth little.
	AccessLifetime = time.Hour
	// RefreshLifetime is how long a connection may lie unused and still be
	// renewed. Every renewal starts it again, so a connection in use does not
	// run out; one forgotten for three months does.
	RefreshLifetime = 90 * 24 * time.Hour
	// CodeLifetime is how long the code from the consent page may take to
	// arrive at the token endpoint. The client exchanges it within seconds.
	CodeLifetime = 10 * time.Minute
)

// ConsentPath is the page in the administration where the operator agrees.
const ConsentPath = "/admin/ai/verbinden"

// Prefixes that make these secrets recognisable, like TokenPrefix.
const (
	clientPrefix  = "hcc_"
	secretPrefix  = "hcs_"
	codePrefix    = "hca_"
	refreshPrefix = "hcr_"
)

// pendingClientLimit bounds how many registered clients nobody has agreed to
// may exist at once. Registration is open to anybody — that is what dynamic
// registration means — so something has to stop it from filling the database.
// At the limit the oldest of them makes room for a new one; see RegisterClient.
const pendingClientLimit = 200

// Client is an assistant that registered itself.
type Client struct {
	ID           string
	Name         string
	RedirectURIs []string
	Confidential bool
	secretHash   string
}

// AllowsRedirect reports whether a code may be sent to this address. Whole
// strings only: a prefix match is how an attacker's path on the same host
// becomes a place a code can be sent.
func (c *Client) AllowsRedirect(uri string) bool {
	for _, u := range c.RedirectURIs {
		if u == uri {
			return true
		}
	}
	return false
}

// OAuth answers the OAuth endpoints and hands out keys through the Store.
type OAuth struct {
	Store *Store
	// Secure is the deployment's HOLZCLOUD_SECURE. It decides the scheme of
	// the addresses published in the metadata, for the same reason the sitemap
	// uses it: a header a client can set must not decide what this server says
	// its own address is.
	Secure bool
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// registrations bounds how often one network may register a client.
	registrations *registrationLimit
}

// NewOAuth builds the endpoints. clientIP says whose address a request came
// from, behind a trusted proxy too; the registration budget is counted on it.
func NewOAuth(store *Store, secure bool, clientIP *web.ClientIPResolver) *OAuth {
	return &OAuth{Store: store, Secure: secure, registrations: newRegistrationLimit(clientIP)}
}

func (o *OAuth) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// Base is this server's address as the request reached it.
func (o *OAuth) Base(r *http.Request) string {
	scheme := "http"
	if o.Secure || r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// ResourceMetadataURL is where a client learns who signs it in. It goes into
// the WWW-Authenticate header of every refused MCP request, which is how a
// client that knows only the address /ai finds everything else.
func (o *OAuth) ResourceMetadataURL(r *http.Request) string {
	return o.Base(r) + "/.well-known/oauth-protected-resource"
}

// HandleResourceMetadata answers RFC 9728: this resource, and who issues keys
// for it. Both are this server.
func (o *OAuth) HandleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	base := o.Base(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 base + "/ai",
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            branding.ProductName,
	})
}

// HandleServerMetadata answers RFC 8414.
func (o *OAuth) HandleServerMetadata(w http.ResponseWriter, r *http.Request) {
	base := o.Base(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
	})
}

// HandleAuthorize sends the browser on to the consent page.
//
// The page lives in the administration, because agreeing needs a signed-in
// administrator and the administration is where signing in, the second factor
// and the password prompt already are. This address exists so the metadata can
// name an endpoint that is not an admin path.
func (o *OAuth) HandleAuthorize(w http.ResponseWriter, r *http.Request) {
	target := ConsentPath
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// registration is what a client sends to register (RFC 7591), as far as it
// matters here.
type registration struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// HandleRegister lets a client introduce itself.
func (o *OAuth) HandleRegister(w http.ResponseWriter, r *http.Request) {
	var req registration
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the registration cannot be read")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 5 {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "between one and five redirect_uris are needed")
		return
	}
	for _, u := range req.RedirectURIs {
		if err := checkRedirectURI(u); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}
	name := strings.TrimSpace(req.ClientName)
	if name == "" {
		name = "MCP client"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	method := req.TokenEndpointAuthMethod
	switch method {
	case "none", "client_secret_basic", "client_secret_post":
	case "":
		// RFC 7591 names client_secret_basic as the default.
		method = "client_secret_basic"
	default:
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "token_endpoint_auth_method must be none, client_secret_basic or client_secret_post")
		return
	}

	// Counted only now, so a registration that is not accepted spends nothing.
	taken, wait, ok := o.registrations.reserve(r)
	if !ok {
		seconds := max(1, int((wait+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		oauthError(w, http.StatusTooManyRequests, "temporarily_unavailable",
			"too many registrations from this network; try again later")
		return
	}
	defer func() {
		// Gives back what was not settled below, on every way out.
		for _, a := range taken {
			a.Refund()
		}
	}()

	client, secret, err := o.Store.RegisterClient(r.Context(), name, req.RedirectURIs, method != "none")
	if err != nil {
		slog.Error("oauth: store client", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "the client could not be stored")
		return
	}
	for _, a := range taken {
		a.Fail()
	}

	resp := map[string]any{
		"client_id":                  client.ID,
		"client_id_issued_at":        o.now().Unix(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs,
		"token_endpoint_auth_method": method,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	}
	if secret != "" {
		resp["client_secret"] = secret
		resp["client_secret_expires_at"] = 0
	}
	writeJSON(w, http.StatusCreated, resp)
}

// checkRedirectURI accepts https addresses, and http only on the loopback
// interface where a desktop client listens for its own callback.
func checkRedirectURI(raw string) error {
	if len(raw) > 2000 {
		return errors.New("a redirect_uri is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return fmt.Errorf("%q is not an absolute address", raw)
	}
	if u.Fragment != "" {
		return fmt.Errorf("%q carries a fragment", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("%q must use https", raw)
}

// AuthRequest is a validated request from the consent page's address.
type AuthRequest struct {
	Client      *Client
	RedirectURI string
	State       string
	Challenge   string
	Scope       string
	Resource    string
}

// ErrAuthRequest marks a request the consent page refuses to show. It is never
// answered with a redirect: an unknown client or an unregistered address is
// exactly the case in which sending the browser anywhere would be wrong.
var ErrAuthRequest = errors.New("oauth: not a valid authorisation request")

// ParseAuthRequest checks the parameters the client put into the address.
func (o *OAuth) ParseAuthRequest(ctx context.Context, q url.Values) (*AuthRequest, error) {
	client, err := o.Store.Client(ctx, q.Get("client_id"))
	if err != nil {
		return nil, fmt.Errorf("%w: unknown client", ErrAuthRequest)
	}
	redirect := q.Get("redirect_uri")
	if redirect == "" && len(client.RedirectURIs) == 1 {
		redirect = client.RedirectURIs[0]
	}
	if !client.AllowsRedirect(redirect) {
		return nil, fmt.Errorf("%w: the redirect address is not registered", ErrAuthRequest)
	}
	if q.Get("response_type") != "code" {
		return nil, fmt.Errorf("%w: only response_type=code", ErrAuthRequest)
	}
	challenge := q.Get("code_challenge")
	if challenge == "" || q.Get("code_challenge_method") != "S256" {
		return nil, fmt.Errorf("%w: PKCE with S256 is required", ErrAuthRequest)
	}
	return &AuthRequest{
		Client:      client,
		RedirectURI: redirect,
		State:       q.Get("state"),
		Challenge:   challenge,
		Scope:       q.Get("scope"),
		Resource:    q.Get("resource"),
	}, nil
}

// Values are the request's parameters again, for the consent form to carry
// from the page to the button.
func (a *AuthRequest) Values() url.Values {
	v := url.Values{}
	v.Set("response_type", "code")
	v.Set("client_id", a.Client.ID)
	v.Set("redirect_uri", a.RedirectURI)
	v.Set("code_challenge", a.Challenge)
	v.Set("code_challenge_method", "S256")
	for k, s := range map[string]string{"state": a.State, "scope": a.Scope, "resource": a.Resource} {
		if s != "" {
			v.Set(k, s)
		}
	}
	return v
}

// RedirectOrigin is the scheme and host the browser is sent to afterwards —
// what the consent page names, and what its form may be answered with.
func (a *AuthRequest) RedirectOrigin() string {
	u, err := url.Parse(a.RedirectURI)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// RedirectHost is the host alone, for the sentence on the consent page.
func (a *AuthRequest) RedirectHost() string {
	u, err := url.Parse(a.RedirectURI)
	if err != nil {
		return ""
	}
	return u.Host
}

// DenyURL is where the browser goes when the operator says no.
func (a *AuthRequest) DenyURL() string {
	v := url.Values{}
	v.Set("error", "access_denied")
	if a.State != "" {
		v.Set("state", a.State)
	}
	return withQuery(a.RedirectURI, v)
}

// Consent is what the operator chose on the consent page.
type Consent struct {
	// WebsiteID is 0 for every website.
	WebsiteID int64
	CanWrite  bool
	// CustomerData lets the key see the customers in orders. It comes from the
	// operator's checkbox and never from the assistant's address.
	CustomerData bool
	UserID       int64
}

// Grant records the operator's yes and returns where to send the browser.
func (o *OAuth) Grant(ctx context.Context, a *AuthRequest, c Consent) (string, error) {
	code := codePrefix + randomString(32)
	var site any
	if c.WebsiteID > 0 {
		site = c.WebsiteID
	}
	_, err := o.Store.DB.Write.ExecContext(ctx,
		`INSERT INTO oauth_codes (code_hash, client_id, redirect_uri, challenge, website_id, can_write, user_id,
		                          expires_at, can_read_customers)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		hash(code), a.Client.ID, a.RedirectURI, a.Challenge, site, boolToInt(c.CanWrite), c.UserID,
		o.now().Add(CodeLifetime).Format(timeLayout), boolToInt(c.CustomerData))
	if err != nil {
		return "", fmt.Errorf("store code: %w", err)
	}
	v := url.Values{}
	v.Set("code", code)
	if a.State != "" {
		v.Set("state", a.State)
	}
	return withQuery(a.RedirectURI, v), nil
}

// HandleToken exchanges a code or a refresh secret for a key.
func (o *OAuth) HandleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "the request cannot be read")
		return
	}
	client, ok := o.authenticateClient(w, r)
	if !ok {
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		o.exchangeCode(w, r, client)
	case "refresh_token":
		o.refresh(w, r, client)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "authorization_code or refresh_token")
	}
}

// authenticateClient finds the client and, for a confidential one, checks its
// secret. A public client proves itself with PKCE and the refresh secret.
func (o *OAuth) authenticateClient(w http.ResponseWriter, r *http.Request) (*Client, bool) {
	id, secret, basic := r.BasicAuth()
	if basic {
		// RFC 6749 §2.3.1: both halves are form-encoded before they are joined.
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id = r.PostForm.Get("client_id")
		secret = r.PostForm.Get("client_secret")
	}
	client, err := o.Store.Client(r.Context(), id)
	if err != nil {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "unknown client")
		return nil, false
	}
	if client.Confidential {
		if subtle.ConstantTimeCompare([]byte(hash(secret)), []byte(client.secretHash)) != 1 {
			oauthError(w, http.StatusUnauthorized, "invalid_client", "the client secret is wrong")
			return nil, false
		}
	}
	return client, true
}

func (o *OAuth) exchangeCode(w http.ResponseWriter, r *http.Request, client *Client) {
	code := r.PostForm.Get("code")
	var (
		clientID, redirect, challenge, expires string
		websiteID                              *int64
		canWrite, customers                    int
	)
	// Deleted as it is read: a code is good for exactly one exchange, and two
	// requests racing with the same code cannot both find it.
	err := o.Store.DB.Write.QueryRowContext(r.Context(),
		`DELETE FROM oauth_codes WHERE code_hash = $1
		 RETURNING client_id, redirect_uri, challenge, website_id, can_write, expires_at, can_read_customers`,
		hash(code)).Scan(&clientID, &redirect, &challenge, &websiteID, &canWrite, &expires, &customers)
	if err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is unknown or already used")
		return
	}
	if clientID != client.ID {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code belongs to another client")
		return
	}
	if uri := r.PostForm.Get("redirect_uri"); uri != "" && uri != redirect {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match")
		return
	}
	if t, perr := time.Parse(timeLayout, expires); perr != nil || o.now().After(t) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code has expired")
		return
	}
	if !pkceMatches(r.PostForm.Get("code_verifier"), challenge) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "code_verifier does not match")
		return
	}

	access := TokenPrefix + randomString(32)
	refresh := refreshPrefix + randomString(32)
	var site any
	if websiteID != nil {
		site = *websiteID
	}
	now := o.now()
	_, err = o.Store.DB.Write.ExecContext(r.Context(),
		`INSERT INTO ai_tokens (name, token_hash, website_id, can_write, is_admin, expires_at, client_id, refresh_hash,
		                        refresh_expires_at, can_read_customers)
		 VALUES ($1, $2, $3, $4, 0, $5, $6, $7, $8, $9)`,
		client.Name, hash(access), site, canWrite, now.Add(AccessLifetime).Format(timeLayout),
		client.ID, hash(refresh), now.Add(RefreshLifetime).Format(timeLayout), customers)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", "the key could not be stored")
		return
	}
	writeTokens(w, access, refresh)
}

// refresh replaces a connection's key and refresh secret.
//
// A secret works exactly once. Every replaced one is remembered, and when one
// comes back somebody holds a copy — and this server cannot tell which of the
// two is the thief — so the whole connection ends: its key, its current refresh
// secret, its row on the key screen. There is no grace period: two parallel
// renewals with one secret end the connection too, as OAuth 2.1 describes it,
// and the operator connects again.
func (o *OAuth) refresh(w http.ResponseWriter, r *http.Request, client *Client) {
	old := r.PostForm.Get("refresh_token")
	access := TokenPrefix + randomString(32)
	refresh := refreshPrefix + randomString(32)

	renewed, ended, err := o.rotate(r.Context(), client.ID, hash(old), hash(access), hash(refresh))
	if err != nil {
		slog.Error("oauth: renew key", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "the key could not be renewed")
		return
	}
	if ended != nil {
		o.reportReuse(context.WithoutCancel(r.Context()), ended)
	}
	if !renewed {
		// The same answer whether the secret was unknown, expired or reused.
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the refresh token is unknown, used or expired")
		return
	}
	writeTokens(w, access, refresh)
}

// endedConnection is a connection that a reused refresh secret ended.
type endedConnection struct {
	id        int64
	name      string
	websiteID *int64
}

// rotate does the renewal, or the ending, in one transaction. The write pool
// has one connection: nothing in here may go through anything but tx.
func (o *OAuth) rotate(ctx context.Context, clientID, oldHash, accessHash, refreshHash string) (bool, *endedConnection, error) {
	now := o.now()
	tx, err := o.Store.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback()

	var id int64
	err = tx.QueryRowContext(ctx,
		`UPDATE ai_tokens
		    SET token_hash = $1, expires_at = $2, refresh_hash = $3, refresh_expires_at = $4
		  WHERE refresh_hash = $5 AND client_id = $6 AND refresh_expires_at > $7
		 RETURNING id`,
		accessHash, now.Add(AccessLifetime).Format(timeLayout),
		refreshHash, now.Add(RefreshLifetime).Format(timeLayout),
		oldHash, clientID, now.Format(timeLayout)).Scan(&id)
	switch {
	case err == nil:
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO oauth_refresh_used (refresh_hash, token_id, used_at) VALUES ($1, $2, $3)`,
			oldHash, id, now.Format(timeLayout)); err != nil {
			return false, nil, err
		}
		// A secret replaced longer ago than one lives has run out anyway.
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM oauth_refresh_used WHERE token_id = $1 AND used_at < $2`,
			id, now.Add(-RefreshLifetime).Format(timeLayout)); err != nil {
			return false, nil, err
		}
		return true, nil, tx.Commit()
	case !errors.Is(err, sql.ErrNoRows):
		return false, nil, err
	}

	var ended endedConnection
	err = tx.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.website_id
		   FROM oauth_refresh_used u JOIN ai_tokens t ON t.id = u.token_id
		  WHERE u.refresh_hash = $1 AND t.client_id = $2`,
		oldHash, clientID).Scan(&ended.id, &ended.name, &ended.websiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	// The remembered secrets go with the row.
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_tokens WHERE id = $1`, ended.id); err != nil {
		return false, nil, err
	}
	if err := tx.Commit(); err != nil {
		return false, nil, err
	}
	return false, &ended, nil
}

// reportReuse tells an administrator why a connection is gone. It runs after
// the commit, and neither the secret nor its digest is written anywhere.
func (o *OAuth) reportReuse(ctx context.Context, c *endedConnection) {
	slog.Warn("oauth: a replaced refresh secret was presented again; the connection was ended",
		"key", c.id, "name", c.name)
	activity.NewStore(o.Store.DB).Log(ctx, activity.Entry{
		ActorEmail: "KI: " + c.name,
		Action:     activity.ActionAIKeyRevoke,
		EntityType: "ai_key",
		EntityID:   c.id,
		WebsiteID:  c.websiteID,
		Metadata:   map[string]any{"name": c.name, "reason": "refresh secret used twice"},
	})
}

func writeTokens(w http.ResponseWriter, access, refresh string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(AccessLifetime / time.Second),
		"refresh_token": refresh,
	})
}

// pkceMatches checks S256: the challenge is the unpadded base64url SHA-256 of
// the verifier.
func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// neverConfirmed picks the registrations nobody has agreed to: no key, and no
// code still waiting to be exchanged. $1 is the present.
const neverConfirmed = `client_id NOT IN (SELECT client_id FROM ai_tokens WHERE client_id IS NOT NULL)
	AND client_id NOT IN (SELECT client_id FROM oauth_codes WHERE expires_at > $1)`

// RegisterClient stores a new client and returns its secret, if it has one.
//
// Registrations nobody agreed to are removed after a day, and when too many are
// waiting the oldest of them make room: a registration is never refused because
// others wait, or anybody could close it for everybody. How often one network
// may register is the other bound, in the handler.
func (s *Store) RegisterClient(ctx context.Context, name string, redirectURIs []string, confidential bool) (*Client, string, error) {
	c := &Client{ID: clientPrefix + randomString(16), Name: name, RedirectURIs: redirectURIs, Confidential: confidential}
	var secret string
	var secretHash any
	if confidential {
		secret = secretPrefix + randomString(32)
		c.secretHash = hash(secret)
		secretHash = c.secretHash
	}

	now := time.Now().UTC()
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", fmt.Errorf("store client: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM oauth_clients WHERE `+neverConfirmed+` AND created_at < $2`,
		now.Format(timeLayout), now.Add(-24*time.Hour).Format(timeLayout)); err != nil {
		return nil, "", fmt.Errorf("prune clients: %w", err)
	}
	// Keeps one place free for the new one. created_at has whole seconds, so
	// the order of insertion decides among equals.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM oauth_clients WHERE rowid IN (
		     SELECT rowid FROM oauth_clients WHERE `+neverConfirmed+`
		      ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET $2)`,
		now.Format(timeLayout), pendingClientLimit-1); err != nil {
		return nil, "", fmt.Errorf("make room for a client: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO oauth_clients (client_id, name, redirect_uris, secret_hash) VALUES ($1, $2, $3, $4)`,
		c.ID, c.Name, strings.Join(redirectURIs, "\n"), secretHash); err != nil {
		return nil, "", fmt.Errorf("store client: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, "", fmt.Errorf("store client: %w", err)
	}
	return c, secret, nil
}

// Client looks a registered client up.
func (s *Store) Client(ctx context.Context, id string) (*Client, error) {
	if id == "" {
		return nil, sql.ErrNoRows
	}
	var (
		c      Client
		uris   string
		secret *string
	)
	err := s.DB.Read.QueryRowContext(ctx,
		`SELECT client_id, name, redirect_uris, secret_hash FROM oauth_clients WHERE client_id = $1`, id).
		Scan(&c.ID, &c.Name, &uris, &secret)
	if err != nil {
		return nil, err
	}
	c.RedirectURIs = strings.Split(uris, "\n")
	if secret != nil {
		c.Confidential = true
		c.secretHash = *secret
	}
	return &c, nil
}

func randomString(n int) string {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		// crypto/rand does not fail on a supported platform; if it ever does,
		// handing out a predictable secret is the one thing worse than stopping.
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func withQuery(base string, v url.Values) string {
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + v.Encode()
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}
