// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package payrexx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Callers write a failed request's error to the log, and the request carries
// its signature: in the address of a read, in the form of a write.
func TestNoErrorCarriesTheSignature(t *testing.T) {
	var sent string
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = r.URL.RawQuery + " " + string(body)
		w.WriteHeader(http.StatusBadGateway)
		// A proxy's error page that repeats what it was asked for.
		io.WriteString(w, "no upstream for "+sent)
	}))
	defer echo.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	calls := map[string]func(c *Client, ctx context.Context) error{
		"read": func(c *Client, ctx context.Context) error {
			_, err := c.GetGateway(ctx, 4711)
			return err
		},
		"create": func(c *Client, ctx context.Context) error {
			_, err := c.CreateGateway(ctx, GatewayRequest{Amount: 100, Currency: "CHF"})
			return err
		},
	}
	for name, call := range calls {
		for failure, setup := range map[string]struct {
			base string
			ctx  context.Context
		}{
			"unreachable": {closed.URL, context.Background()},
			"cancelled":   {closed.URL, cancelled},
			"bad address": {"http://payrexx.invalid/%zz", context.Background()},
			"error page":  {echo.URL, context.Background()},
		} {
			t.Run(name+", "+failure, func(t *testing.T) {
				c := &Client{Instance: "example", Secret: "geheim", BaseURL: setup.base}
				err := call(c, setup.ctx)
				if err == nil {
					t.Fatal("no error")
				}
				// Both signatures contain no more than this of the request.
				leaks := []string{c.Signature(nil), url.QueryEscape(c.Signature(nil))}
				if failure != "error page" {
					leaks = append(leaks, "ApiSignature")
				} else if values, perr := url.ParseQuery(strings.ReplaceAll(sent, " ", "&")); perr == nil {
					for _, sig := range values["ApiSignature"] {
						leaks = append(leaks, sig, url.QueryEscape(sig))
					}
				}
				for _, leak := range leaks {
					if strings.Contains(err.Error(), leak) {
						t.Errorf("the error carries %q: %v", leak, err)
					}
				}
				if failure == "cancelled" && !errors.Is(err, context.Canceled) {
					t.Errorf("the cause is lost: %v", err)
				}
			})
		}
	}
}
