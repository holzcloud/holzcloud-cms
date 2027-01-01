// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"errors"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/holzcloud/holzcloud-cms/internal/i18n"
)

// MaxFormBytes is what an admin request may send unless its address takes
// files.
const MaxFormBytes = 1 << 20

// multipartMemory is what ParseMultipartForm may keep in memory, the same as
// net/http's own default. It is above MaxFormBytes on purpose: a request under
// the ordinary limit never reaches the disk.
const multipartMemory = 32 << 20

// BodyRule is how much one request may send and what it gets when it sends
// more.
type BodyRule struct {
	// Limit is the number of bytes of the whole request. Zero means
	// MaxFormBytes.
	Limit int64
	// TooLarge answers a request over the limit. Nil means a plain 413.
	TooLarge http.Handler
}

// LimitBody bounds the body of every request and parses a multipart form before
// anything behind it does. rule is asked for multipart requests only, because
// only a form with files may be allowed more than MaxFormBytes; a nil rule
// gives every request the zero BodyRule.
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
			if isMultipart && rule != nil {
				br = rule(r)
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
	http.Error(w, i18n.T(i18n.FromRequest(r), "The form and its files are too large."),
		http.StatusRequestEntityTooLarge)
}
