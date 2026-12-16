// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/totp"
)

type studio struct {
	browser *chrome
	demo    *demo
	port    int
	version string
	dir     string
}

// shot is one admin picture. prepare, when set, runs after the page has loaded.
type shot struct {
	name, path    string
	width, height int
	prepare       string
}

func (s *studio) url(path string) string {
	return fmt.Sprintf("http://localhost:%d%s", s.port, path)
}

// submit puts values into fields, found by selector, and sends their form with
// the button that can be seen.
func (s *studio) submit(values map[string]string, button string) error {
	v, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return s.browser.eval(fmt.Sprintf(`(() => {
		let form;
		for (const [selector, value] of Object.entries(%s)) {
			const field = document.querySelector(selector);
			if (!field) throw new Error('no field ' + selector);
			field.value = value;
			field.dispatchEvent(new Event('input', {bubbles: true}));
			form = field.form;
		}
		const send = [...form.querySelectorAll('button[type=submit], button:not([type])')]
			.find(b => !b.classList.contains('sr-only') && (%q === '' || b.textContent.trim() === %[2]q));
		if (!send) throw new Error('no submit button');
		setTimeout(() => form.requestSubmit(send), 0);
	})()`, v, button), nil)
}

func (s *studio) login() error {
	b := s.browser
	if err := b.navigate(s.url("/admin/login")); err != nil {
		return err
	}
	if err := b.awaitLoad(func() error {
		return s.submit(map[string]string{"input[name=email]": demoEmail, "input[type=password]": demoPassword}, "")
	}); err != nil {
		return err
	}
	code, err := totp.Code(s.demo.totpSecret, time.Now())
	if err != nil {
		return err
	}
	if err := b.awaitLoad(func() error {
		return s.submit(map[string]string{"input[name=code]": code}, "")
	}); err != nil {
		return err
	}
	// One page in between takes whatever message greets a new session.
	return b.navigate(s.url("/admin/"))
}

// settle waits for fonts, images, htmx requests and transitions.
func (s *studio) settle() error {
	if err := s.browser.eval(`document.fonts.ready.then(() => true)`, nil); err != nil {
		return err
	}
	time.Sleep(1200 * time.Millisecond)
	return nil
}

func (s *studio) save(name string, full bool) error {
	img, err := s.browser.capture(full)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, name), img, 0o644)
}

func (s *studio) admin(shots []shot) ([]string, error) {
	var names []string
	for _, sh := range shots {
		if err := s.one(sh); err != nil {
			return nil, fmt.Errorf("%s: %w", sh.name, err)
		}
		names = append(names, sh.name+".png")
		fmt.Println("took", sh.name)
	}
	return names, nil
}

func (s *studio) one(sh shot) error {
	b := s.browser
	if err := b.viewport(sh.width, sh.height); err != nil {
		return err
	}
	if err := b.navigate(s.url(sh.path)); err != nil {
		return err
	}
	if sh.prepare != "" {
		if err := s.settle(); err != nil {
			return err
		}
		if err := b.eval(sh.prepare, nil); err != nil {
			return err
		}
	}
	if err := s.settle(); err != nil {
		return err
	}
	// A redirect to the sign-in page or an error page would photograph fine.
	var page struct {
		Path, Text string
	}
	if err := b.eval(`(() => {
		window.scrollTo(0, 0);
		if (document.activeElement) document.activeElement.blur();
		return {path: location.pathname, text: document.body.innerText};
	})()`, &page); err != nil {
		return err
	}
	want, _, _ := strings.Cut(sh.path, "?")
	if page.Path != want {
		return fmt.Errorf("ended on %s instead of %s", page.Path, want)
	}
	if !strings.Contains(page.Text, s.version) {
		return errors.New("the page does not show the version " + s.version)
	}
	return s.save(sh.name+".png", false)
}

// repository takes the pictures of docs/screenshots and returns their files.
func (s *studio) repository() ([]string, error) {
	w := fmt.Sprintf("/admin/websites/%d", s.demo.website)
	names, err := s.admin([]shot{
		{"admin-pages", w + "/pages", 1440, 900, ""},
		{"custom-fields", w + "/felder", 1440, 860, ""},
		{"design", w + "/design", 1440, 900, ""},
		{"editor", fmt.Sprintf("%s/pages/%d/edit", w, s.demo.pages["home"]), 1440, 900, ""},
		{"media-library", w + "/media", 1280, 1000, ""},
		{"privacy", w + "/datenschutz?email=" + petraEmail, 1440, 900, ""},
		{"shop-overview", w + "/shop/uebersicht", 1440, 900, ""},
		{"values", w + "/werte", 1440, 900, ""},
		{"whats-new", "/admin/neuerungen", 1300, 900, ""},
	})
	if err != nil {
		return nil, err
	}

	b := s.browser
	if err := b.viewport(1200, 900); err != nil {
		return nil, err
	}
	if err := b.navigate(fmt.Sprintf("http://%s:%d/", demoHost, s.port)); err != nil {
		return nil, err
	}
	if err := s.settle(); err != nil {
		return nil, err
	}
	var title string
	if err := b.eval(`document.title`, &title); err != nil {
		return nil, err
	}
	if !strings.Contains(title, "Velowerkstatt") {
		return nil, fmt.Errorf("public-site: unexpected page %q", title)
	}
	if err := s.save("public-site.jpg", true); err != nil {
		return nil, err
	}
	fmt.Println("took public-site")
	return append(names, "public-site.jpg"), nil
}

// website takes the three pictures only the project's website shows. They come
// last because they change the demo: two more languages, the prices written out
// and two saved versions of one page.
func (s *studio) website(ctx context.Context) ([]string, error) {
	if err := s.demo.prepareWebsiteShots(ctx); err != nil {
		return nil, err
	}
	w := fmt.Sprintf("/admin/websites/%d", s.demo.website)
	b := s.browser

	edit := fmt.Sprintf("%s/pages/%d/edit", w, s.demo.pages["werkstatt"])
	for _, v := range []struct{ minutes, level, added string }{
		{"45", "leicht", ""},
		{"60", "mittel", "\n\n\n" + extra.AddedLine + "\n"},
	} {
		if err := b.navigate(s.url(edit)); err != nil {
			return nil, err
		}
		var text string
		if err := b.eval(`document.querySelector('textarea[name*=markdown], textarea[name=content]').value`, &text); err != nil {
			return nil, err
		}
		values := map[string]string{"[name*=dauer]": v.minutes, "select[name*=schwierigkeit]": v.level}
		if v.added != "" {
			values["textarea[name*=markdown], textarea[name=content]"] = strings.TrimRight(text, " \r\n") + v.added
		}
		if err := b.awaitLoad(func() error { return s.submit(values, "Save changes") }); err != nil {
			return nil, fmt.Errorf("save a version: %w", err)
		}
	}

	history := fmt.Sprintf("%s/pages/%d/revisions", w, s.demo.pages["werkstatt"])
	if err := b.navigate(s.url(history)); err != nil {
		return nil, err
	}
	var compare string
	if err := b.eval(`document.querySelector('a[href*=vergleich]').getAttribute('href')`, &compare); err != nil {
		return nil, err
	}

	return s.admin([]shot{
		{"translations", w + "/uebersetzungen", 1280, 1000, ""},
		{"seo", fmt.Sprintf("%s/pages/%d/edit", w, s.demo.pages["service"]), 1280, 1000,
			`[...document.querySelectorAll('main button, main a, main label, main summary')]
				.find(e => e.textContent.trim() === 'SEO').click()`},
		{"comparison", compare, 1280, 1000, ""},
	})
}
