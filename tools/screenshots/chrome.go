// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// chrome is a minimal client of the DevTools protocol over
// --remote-debugging-pipe: JSON messages ended by a NUL byte, written to the
// browser's file descriptor 3 and read from its descriptor 4. One command is in
// flight at a time, which is all a row of screenshots needs.
type chrome struct {
	cmd     *exec.Cmd
	in      *os.File
	out     *os.File
	msgs    chan message
	session string
	next    int
	loads   int
}

type message struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

const answerWithin = 30 * time.Second

func findChrome(path string) (string, error) {
	if path != "" {
		return exec.LookPath(path)
	}
	for _, c := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"google-chrome", "chromium", "chromium-browser",
	} {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chrome or Chromium found, name one with -chrome")
}

func startChrome(ctx context.Context, path, profile string) (*chrome, error) {
	toRead, toWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	fromRead, fromWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, "--headless=new", "--remote-debugging-pipe",
		"--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--hide-scrollbars", "--force-color-profile=srgb", "--lang=en-US", "about:blank")
	cmd.ExtraFiles = []*os.File{toRead, fromWrite}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", path, err)
	}
	toRead.Close()
	fromWrite.Close()

	c := &chrome{cmd: cmd, in: toWrite, out: fromRead, msgs: make(chan message, 1024)}
	go func() {
		defer close(c.msgs)
		r := bufio.NewReader(fromRead)
		for {
			b, err := r.ReadBytes(0)
			if err != nil {
				return
			}
			var m message
			if json.Unmarshal(b[:len(b)-1], &m) == nil {
				c.msgs <- m
			}
		}
	}()

	var target struct {
		TargetID string `json:"targetId"`
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	err = c.call("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	if err == nil {
		err = c.call("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	}
	if err == nil {
		c.session = attached.SessionID
		err = c.call("Page.enable", nil, nil)
	}
	if err == nil {
		// The admin asks for ui-monospace; what a headless browser falls back
		// to is Courier, which no visitor sees.
		mono := "DejaVu Sans Mono"
		if runtime.GOOS == "darwin" {
			mono = "Menlo"
		}
		err = c.call("Page.setFontFamilies", map[string]any{"fontFamilies": map[string]any{"fixed": mono}}, nil)
	}
	if err == nil {
		// Not the machine's setting: the pictures are of the light theme, also
		// when they are taken in the evening.
		err = c.call("Emulation.setEmulatedMedia", map[string]any{
			"features": []map[string]string{{"name": "prefers-color-scheme", "value": "light"}},
		}, nil)
	}
	if err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *chrome) close() {
	c.session = ""
	_ = c.call("Browser.close", nil, nil)
	c.in.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = c.cmd.Process.Kill()
		<-done
	}
	c.out.Close()
}

// receive reads the next message and counts the page loads that pass by.
func (c *chrome) receive(deadline <-chan time.Time) (message, error) {
	select {
	case m, ok := <-c.msgs:
		if !ok {
			return m, errors.New("the browser closed the pipe")
		}
		if m.Method == "Page.loadEventFired" {
			c.loads++
		}
		return m, nil
	case <-deadline:
		return message{}, errors.New("the browser did not answer in time")
	}
}

func (c *chrome) call(method string, params, result any) error {
	c.next++
	req := map[string]any{"id": c.next, "method": method}
	if params != nil {
		req["params"] = params
	}
	if c.session != "" {
		req["sessionId"] = c.session
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := c.in.Write(append(b, 0)); err != nil {
		return err
	}
	deadline := time.After(answerWithin)
	for {
		m, err := c.receive(deadline)
		if err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		if m.ID != c.next {
			continue
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		if result != nil {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	}
}

// awaitLoad runs an action that leaves the page and waits for the next one.
func (c *chrome) awaitLoad(action func() error) error {
	before := c.loads
	if err := action(); err != nil {
		return err
	}
	deadline := time.After(answerWithin)
	for c.loads == before {
		if _, err := c.receive(deadline); err != nil {
			return fmt.Errorf("waiting for the page: %w", err)
		}
	}
	return nil
}

func (c *chrome) navigate(url string) error {
	return c.awaitLoad(func() error {
		var r struct {
			ErrorText string `json:"errorText"`
		}
		if err := c.call("Page.navigate", map[string]any{"url": url}, &r); err != nil {
			return err
		}
		if r.ErrorText != "" {
			return fmt.Errorf("%s: %s", url, r.ErrorText)
		}
		return nil
	})
}

// eval runs a script in the page and decodes what it returns into result.
func (c *chrome) eval(script string, result any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	params := map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true}
	if err := c.call("Runtime.evaluate", params, &r); err != nil {
		return err
	}
	if e := r.ExceptionDetails; e != nil {
		return fmt.Errorf("script: %s %s", e.Text, e.Exception.Description)
	}
	if result != nil {
		return json.Unmarshal(r.Result.Value, result)
	}
	return nil
}

func (c *chrome) viewport(width, height int) error {
	return c.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false,
	}, nil)
}

// capture photographs the viewport as PNG, or with full the whole page as JPEG.
func (c *chrome) capture(full bool) ([]byte, error) {
	params := map[string]any{"format": "png"}
	if full {
		var m struct {
			Size struct {
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"cssContentSize"`
		}
		if err := c.call("Page.getLayoutMetrics", nil, &m); err != nil {
			return nil, err
		}
		params = map[string]any{"format": "jpeg", "quality": 85, "captureBeyondViewport": true,
			"clip": map[string]any{"x": 0, "y": 0, "width": m.Size.Width, "height": m.Size.Height, "scale": 1}}
	}
	var r struct {
		Data string `json:"data"`
	}
	if err := c.call("Page.captureScreenshot", params, &r); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(r.Data)
}
