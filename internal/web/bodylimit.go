// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"errors"
	"fmt"
	"html"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/holzcloud/holzcloud-cms/internal/i18n"
)

// MaxFormBytes is what an admin request may send unless a BodyRule allows more.
const MaxFormBytes = 1 << 20

// MaxSignedInFormBytes is what a signed-in operator may send to an address
// that takes no files: the bound net/http itself puts on a form, and room for
// any page text.
const MaxSignedInFormBytes = 10 << 20

// multipartMemory is what ParseMultipartForm may keep in memory, the same as
// net/http's own default. It is above MaxFormBytes on purpose: a request under
// the ordinary limit never reaches the disk.
const multipartMemory = 32 << 20

// BodyRule is how much one request may send and what it gets when it sends
// more.
type BodyRule struct {
	// Limit is the number of bytes of a whole multipart request. Zero means
	// MaxFormBytes.
	Limit int64
	// FormLimit is the same for a request without files, which is read into
	// memory as a whole: zero means MaxFormBytes, and no rule raises it above
	// MaxSignedInFormBytes.
	FormLimit int64
	// TooLarge answers a request over the limit. Nil means a plain 413.
	TooLarge http.Handler
}

// LimitBody bounds the body of every request and parses a multipart form before
// anything behind it does. rule is asked for a multipart request and for one
// that is, or may be, over MaxFormBytes; a nil rule gives every request the
// zero BodyRule.
//
// The parsing happens here so that one place owns the temporary files the
// parser writes. Middleware further in works on copies of the request, and
// net/http removes only the files of the request it created itself. Parsed
// here, every copy shares one form, and one deferred removal covers success,
// refusal and panic.
func LimitBody(rule func(*http.Request) BodyRule) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Decided the way net/http decides it, whatever the method:
			// FormValue parses a multipart body on a GET too.
			mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			isMultipart := err == nil && mediaType == "multipart/form-data"

			var br BodyRule
			// An undeclared length is -1 and may turn out to be anything.
			if rule != nil && (isMultipart || r.ContentLength < 0 || r.ContentLength > MaxFormBytes) {
				br = rule(r)
			}
			if !isMultipart {
				br.Limit = min(br.FormLimit, MaxSignedInFormBytes)
			}
			if br.Limit == 0 {
				br.Limit = MaxFormBytes
			}
			if br.TooLarge == nil {
				br.TooLarge = http.HandlerFunc(bodyTooLarge)
			}

			if r.ContentLength > br.Limit {
				br.TooLarge.ServeHTTP(w, r)
				return
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, br.Limit)
			}
			// Everything else is left unread: a handler would otherwise lose
			// the error of its own ParseForm.
			if !isMultipart {
				next.ServeHTTP(w, r)
				return
			}

			defer func() {
				if r.MultipartForm == nil {
					return
				}
				if err := r.MultipartForm.RemoveAll(); err != nil {
					slog.Error("remove temporary upload files", "err", err, "path", LogPath(r.URL.Path))
				}
			}()
			if err := r.ParseMultipartForm(multipartMemory); err != nil {
				var maxBytes *http.MaxBytesError
				if errors.As(err, &maxBytes) || errors.Is(err, multipart.ErrMessageTooLarge) {
					br.TooLarge.ServeHTTP(w, r)
					return
				}
				// An unreadable form is refused further in, by the CSRF check
				// or the handler. What is left of the body is withheld, so that
				// no second attempt can parse it into files nobody removes.
				if r.MultipartForm == nil {
					r.Body = unreadableBody{}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

var errUnreadableForm = errors.New("the multipart form could not be read")

// unreadableBody stands in for a body whose form could not be parsed.
type unreadableBody struct{}

func (unreadableBody) Read([]byte) (int, error) { return 0, errUnreadableForm }
func (unreadableBody) Close() error             { return nil }

// bodyTooLarge is the default refusal. It runs outside the language middleware,
// so the language comes from the browser.
func bodyTooLarge(w http.ResponseWriter, r *http.Request) {
	RefuseLargeForm(w, r, i18n.FromRequest(r))
}

// RefuseLargeForm says, in the language lang, that the form was too large.
//
// htmx puts nothing into the page but a successful answer, so a 413 would leave
// the button doing nothing. Its request gets the sentence as a notice at the top
// of the page instead, and the form keeps what was typed.
func RefuseLargeForm(w http.ResponseWriter, r *http.Request, lang string) {
	// Named, because the catalogue's collector takes a literal handed to an
	// Add for a sentence.
	const htmxRequest = "HX-Request"
	message := i18n.T(lang, "The form and its files are too large.")
	w.Header().Add("Vary", htmxRequest)
	if r.Header.Get(htmxRequest) != "true" {
		http.Error(w, message, http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Retarget", "#flash-area")
	w.Header().Set("HX-Reswap", "innerHTML")
	fmt.Fprintf(w, `<div class="flash flash--error">%s</div>`, html.EscapeString(message))
}
