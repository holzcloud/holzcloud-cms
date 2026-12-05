// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
)

// echoArchive packs the test module as an uploadable zip.
func echoArchive(t *testing.T, anpassen func(*Manifest)) []byte {
	t.Helper()
	m := goodManifest()
	m.ID = "echo"
	m.Name = "Echo"
	m.Hooks = []string{HookContent, HookEvent, HookAdmin}
	m.Permissions = []string{PermStore, PermLog}
	m.Admin = &AdminEntry{Label: "Echo", PerWebsite: true}
	if anpassen != nil {
		anpassen(&m)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(ManifestName)
	json.NewEncoder(w).Encode(m)
	w, _ = zw.Create(ModuleName)
	w.Write(echoModule(t))
	w, _ = zw.Create(AssetDir + "stil.css")
	w.Write([]byte(".echo{}"))
	zw.Close()
	return buf.Bytes()
}

func neuerManager(t *testing.T) (*Manager, *Store, int64) {
	t.Helper()
	dir := t.TempDir()
	database := dbtest.OpenAt(t, filepath.Join(dir, "t.sqlite"))
	ws, err := domain.NewStore(database).CreateWebsite(context.Background(), "Velowerkstatt", "")
	if err != nil {
		t.Fatal(err)
	}

	store := NewStore(database)
	ctx := context.Background()
	rt, err := NewRuntime(ctx, store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close(context.Background()) })

	m, err := NewManager(ctx, store, rt, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return m, store, ws.ID
}

func einspielen(t *testing.T, m *Manager, a []byte) *Manifest {
	t.Helper()
	man, err := m.Install(context.Background(), bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	return man
}

func TestTheWholeWayFromTheZipToThePage(t *testing.T) {
	m, _, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))

	// Installed means off. Look first, then switch on.
	st, err := m.Get(ctx, "echo")
	if err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.Running {
		t.Fatalf("freshly installed and already active: %+v", st)
	}
	// And switched off it touches no page.
	if got := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "Start", HTML: "<p>x</p>"}); got != "<p>x</p>" {
		t.Errorf("ein ausgeschaltetes Plugin hat gefiltert: %q", got)
	}

	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	// Switched on but assigned to no website yet: still nothing.
	if got := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "Start", HTML: "<p>x</p>"}); got != "<p>x</p>" {
		t.Errorf("filtering happened with no mapping: %q", got)
	}

	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}
	if got := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "Start", HTML: "<p>x</p>"}); got != "<p>x</p><!-- echo -->" {
		t.Errorf("the page was not filtered: %q", got)
	}
	// Another website stays untouched.
	if got := m.FilterContent(ctx, site+1, ContentIn{WebsiteID: site + 1, Slug: "home", Title: "Start", HTML: "<p>x</p>"}); got != "<p>x</p>" {
		t.Errorf("another website was filtered: %q", got)
	}

	// The extra file lies on disk, under the plugin.
	if b, err := os.ReadFile(m.AssetPath("echo", "stil.css")); err != nil || string(b) != ".echo{}" {
		t.Errorf("Beigabe: %q %v", b, err)
	}
}

func TestAusschaltenUndEntfernen(t *testing.T) {
	m, store, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}

	if err := m.Disable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.Get(ctx, "echo"); st.Running {
		t.Error("it still runs after being switched off")
	}
	if got := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "", HTML: "<p>x</p>"}); got != "<p>x</p>" {
		t.Errorf("filtering happened after it was switched off: %q", got)
	}

	// Something in its own store, so that removing has something to take along.
	if err := store.StoreSet(ctx, "echo", site, "farbe", "grün"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.root(), "echo")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the directory is missing before the removal: %v", err)
	}

	if err := m.Remove(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("das Verzeichnis blieb liegen")
	}
	if _, err := m.Get(ctx, "echo"); err == nil {
		t.Error("the plugin is still in the database")
	}
}

func TestNeustartLaedtWasEingeschaltetIst(t *testing.T) {
	m, store, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}

	// Ein zweiter Manager auf demselben Verzeichnis ist ein Neustart.
	rt2, err := NewRuntime(ctx, store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer rt2.Close(ctx)
	m2, err := NewManager(ctx, store, rt2, m.dataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "", HTML: "<p>x</p>"}); got != "<p>x</p><!-- echo -->" {
		t.Errorf("after the restart it does not filter: %q", got)
	}
}

func TestFehlendesModulIstKeinAbsturz(t *testing.T) {
	m, store, _ := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}

	// Somebody has deleted the file.
	if err := os.Remove(filepath.Join(m.root(), "echo", ModuleName)); err != nil {
		t.Fatal(err)
	}
	rt2, err := NewRuntime(ctx, store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer rt2.Close(ctx)

	// A broken module must not stop a server that serves four other websites
	// from starting.
	m2, err := NewManager(ctx, store, rt2, m.dataDir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("ein fehlendes Modul hat den Start verhindert: %v", err)
	}
	st, _ := m2.Get(ctx, "echo")
	if st.Running {
		t.Error("it runs although the module is missing")
	}
	if st.LastError == "" {
		t.Error("the reason is nowhere")
	}
}

func TestEinschaltenMeldetWennEsNichtHochkommt(t *testing.T) {
	m, _, _ := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := os.Remove(filepath.Join(m.root(), "echo", ModuleName)); err != nil {
		t.Fatal(err)
	}
	// No green tick for something that is not running.
	if err := m.Enable(ctx, "echo"); err == nil {
		t.Error("Enable meldete Erfolg, obwohl das Modul fehlt")
	}
}

func TestEreignisErreichtDasPlugin(t *testing.T) {
	m, store, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}

	m.Emit("test", site, map[string]string{"tue": "schreiben", "key": "k", "value": "v"})

	// Emit does not wait — a plugin that learns slowly about a saved page must
	// not make saving slow.
	var gefunden bool
	for i := 0; i < 100 && !gefunden; i++ {
		if _, ok, _ := store.StoreGet(ctx, "echo", site, "k"); ok {
			gefunden = true
			break
		}
		waitABit()
	}
	if !gefunden {
		t.Error("the event did not arrive")
	}
}

func TestTheAdminScreenAndTheSidebar(t *testing.T) {
	m, _, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}

	links := m.AdminLinks()
	if len(links) != 1 || links[0].Label != "Echo" || !links[0].PerWebsite {
		t.Errorf("Seitenleiste: %+v", links)
	}
	// The test module does not answer "admin", so it hands back nothing. That
	// must not be a fault.
	if _, err := m.Admin(ctx, "echo", AdminIn{WebsiteID: site, Method: "GET"}); err != nil {
		t.Errorf("Admin: %v", err)
	}
}

func TestAddressesAreServedOnlyByTheirOwner(t *testing.T) {
	m, _, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, func(mf *Manifest) {
		mf.Hooks = append(mf.Hooks, HookRoute)
		mf.Routes = []string{"/echo"}
	}))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}

	if _, ok := m.RouteOwner("/echo", site); !ok {
		t.Error("die beanspruchte Adresse hat keinen Besitzer")
	}
	// Not on a website the plugin is not assigned to.
	if _, ok := m.RouteOwner("/echo", site+1); ok {
		t.Error("die Adresse gilt auf einer fremden Website")
	}
	if _, ok := m.RouteOwner("/etwas-anderes", site); ok {
		t.Error("an unclaimed address has an owner")
	}
}

func TestBeigabenPfadKannNichtEntkommen(t *testing.T) {
	m, _, _ := neuerManager(t)
	for _, name := range []string{"../plugin.wasm", "../../t.sqlite", "/etc/passwd", "a/../../x"} {
		if p := m.AssetPath("echo", name); p != "" {
			t.Errorf("%q ergab einen Pfad: %s", name, p)
		}
	}
	if p := m.AssetPath("../andere", "stil.css"); p != "" {
		t.Errorf("an escaping key yielded a path: %s", p)
	}
}

func TestTwoPluginsFilterInAStableOrder(t *testing.T) {
	m, _, site := neuerManager(t)
	ctx := context.Background()
	for _, id := range []string{"bbb", "aaa"} {
		einspielen(t, m, echoArchive(t, func(mf *Manifest) { mf.ID = id; mf.Name = id }))
		if err := m.Enable(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := m.SetWebsites(ctx, id, []int64{site}); err != nil {
			t.Fatal(err)
		}
	}
	// Both append the same token; what matters is that it happens twice and is
	// the same on every run.
	erste := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "", HTML: "<p>x</p>"})
	if strings.Count(erste, "<!-- echo -->") != 2 {
		t.Fatalf("not both filtered: %q", erste)
	}
	for i := 0; i < 5; i++ {
		if got := m.FilterContent(ctx, site, ContentIn{WebsiteID: site, Slug: "home", Title: "", HTML: "<p>x</p>"}); got != erste {
			t.Fatalf("die Reihenfolge schwankt: %q gegen %q", got, erste)
		}
	}
}

// waitABit is a short sleep, so that the intent stays readable in the test.
func waitABit() { time.Sleep(10 * time.Millisecond) }

func TestServesNeedsTheHookTheWebsiteAndTheModule(t *testing.T) {
	var none *Manager
	if none.Serves("echo", HookContent, 1) {
		t.Error("a nil manager serves a hook")
	}

	m, _, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if m.Serves("echo", HookContent, site) {
		t.Error("an installed plugin that is not switched on serves a hook")
	}
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if m.Serves("echo", HookContent, site) {
		t.Error("a plugin serves a website it does not act on")
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}
	if !m.Serves("echo", HookContent, site) {
		t.Error("a plugin does not serve a hook it declares on a website it acts on")
	}
	if m.Serves("echo", "privacy", site) {
		t.Error("a plugin serves a hook it does not declare")
	}
	if !m.ActsOn("echo", site) || m.ActsOn("echo", site+1) || none.ActsOn("echo", site) {
		t.Error("ActsOn does not follow the websites the plugin was switched on for")
	}
	if m.Serves("unknown", HookContent, site) {
		t.Error("an unknown plugin serves a hook")
	}
	if m.Serves("echo", HookContent, site+1) {
		t.Error("a plugin serves another website")
	}
}

// A request dropped while a plugin is being switched on: the browser
// navigates away or the tab closes, and the request context is cancelled. The
// switch-on is one sequence and must finish whatever the browser does, or the
// plugin stays enabled and not running until the next restart.
func TestEnableOutlivesTheRequestThatStartedIt(t *testing.T) {
	m, _, site := neuerManager(t)
	bg := context.Background()
	einspielen(t, m, echoArchive(t, nil))

	gone, cancel := context.WithCancel(bg)
	cancel()
	if err := m.Enable(gone, "echo"); err != nil {
		t.Fatalf("Enable with the request already gone: %v", err)
	}
	st, err := m.Get(bg, "echo")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || !st.Running {
		t.Fatalf("enabled=%v running=%v, both must be true", st.Enabled, st.Running)
	}
	if err := m.SetWebsites(bg, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}
	got := m.FilterContent(bg, site, ContentIn{WebsiteID: site, Slug: "home", HTML: "<p>x</p>"})
	if got != "<p>x</p><!-- echo -->" {
		t.Errorf("the page was not filtered: %q", got)
	}
}

// The window itself: the row is committed as enabled and the request is
// gone before Sync reads it. The reconciliation must still load the plugin.
func TestSyncFinishesWhenTheRequestIsGone(t *testing.T) {
	m, store, _ := neuerManager(t)
	bg := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := store.SetEnabled(bg, "echo", true); err != nil {
		t.Fatal(err)
	}

	gone, cancel := context.WithCancel(bg)
	cancel()
	if err := m.Sync(gone); err != nil {
		t.Fatalf("Sync with the request gone: %v", err)
	}
	if !m.rt.Loaded("echo") {
		t.Error("the plugin is enabled in the database and not loaded")
	}
}

// The reason a load failed must survive the request it was found in, or
// the operator sees a plugin that is not running and nothing saying why.
func TestTheReasonIsRecordedWhenTheRequestIsGone(t *testing.T) {
	m, _, _ := neuerManager(t)
	bg := context.Background()
	einspielen(t, m, echoArchive(t, nil))

	gone, cancel := context.WithCancel(bg)
	cancel()
	m.note(gone, "echo", errors.New("the module cannot be started: test reason"))

	st, err := m.Get(bg, "echo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.LastError, "test reason") {
		t.Errorf("the reason was lost with the request: %q", st.LastError)
	}
}

// End to end: a failed switch-on with the request gone still says why,
// both in the error and on the plugin.
func TestEnableWithTheRequestGoneStillSaysWhy(t *testing.T) {
	m, _, _ := neuerManager(t)
	bg := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := os.Remove(filepath.Join(m.root(), "echo", ModuleName)); err != nil {
		t.Fatal(err)
	}

	gone, cancel := context.WithCancel(bg)
	cancel()
	err := m.Enable(gone, "echo")
	if err == nil || !strings.Contains(err.Error(), "missing from disk") {
		t.Fatalf("expected the missing module as the reason, got: %v", err)
	}
	st, gerr := m.Get(bg, "echo")
	if gerr != nil {
		t.Fatal(gerr)
	}
	if st.LastError == "" {
		t.Error("no reason is recorded on the plugin")
	}
}

// Concurrent reconciliations of one enabled plugin compile and start
// its module once, not once per caller.
func TestConcurrentSyncsLoadAPluginOnce(t *testing.T) {
	m, store, _ := neuerManager(t)
	bg := context.Background()
	einspielen(t, m, echoArchive(t, nil))
	if err := store.SetEnabled(bg, "echo", true); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	m.log = slog.New(slog.NewTextHandler(&buf, nil))

	const callers = 4
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- m.Sync(bg)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Sync: %v", err)
		}
	}
	if !m.rt.Loaded("echo") {
		t.Error("the plugin is not loaded")
	}
	if n := strings.Count(buf.String(), `msg="plugin loaded"`); n != 1 {
		t.Errorf("the plugin was loaded %d times, expected once:\n%s", n, buf.String())
	}
}

// A route whose plugin is being replaced answers "busy, come back", not "this
// page does not exist". An upgrade unloads the running instance, compiles the
// new one for the better part of a second and only then rebuilds the routes:
// callers queued on the old instance, and callers arriving in the gap, used to
// get ErrNotLoaded, which HandleRoute turned into a decline and the middleware
// into a 404 for the plugin's own address.
func TestARouteBeingReplacedAnswersBusy(t *testing.T) {
	m, _, site := neuerManager(t)
	ctx := context.Background()
	einspielen(t, m, echoArchive(t, func(man *Manifest) {
		man.Hooks = append(man.Hooks, HookRoute)
		man.Routes = []string{"/echo"}
	}))
	if err := m.Enable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetWebsites(ctx, "echo", []int64{site}); err != nil {
		t.Fatal(err)
	}
	in := RequestIn{WebsiteID: site, Method: "GET", Path: "/echo"}
	busy := func(t *testing.T, what string, err error) {
		t.Helper()
		var u *UnavailableError
		if !errors.As(err, &u) || !errors.Is(err, ErrBusy) || u.RetryAfter <= 0 {
			t.Errorf("%s: got %v, want a busy UnavailableError with a Retry-After", what, err)
		}
	}

	// A caller queued on the instance that is being retired.
	old := instanceOf(m.rt)
	old.lock <- struct{}{} // stands in for the call that is running
	queued := make(chan error, 1)
	go func() {
		_, _, err := m.HandleRoute(ctx, site, in)
		queued <- err
	}()
	waitFor(t, "one caller in the line", waiters(m.rt, 1))
	unloaded := make(chan struct{})
	go func() {
		m.rt.Unload(ctx, "echo")
		close(unloaded)
	}()
	waitFor(t, "the instance to be marked closed", old.closed.Load)
	old.release()
	busy(t, "a caller queued on the replaced instance", <-queued)
	<-unloaded

	// A caller in the gap before the new instance is there.
	_, ok, err := m.HandleRoute(ctx, site, in)
	if ok {
		t.Fatal("answered with no instance loaded")
	}
	busy(t, "a caller between the unload and the load", err)

	// Once the plugin is back, the route is served again, and a plugin that is
	// switched off for good is no longer the route's owner at all.
	if err := m.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.HandleRoute(ctx, site, in); err != nil {
		t.Errorf("after the reload: %v", err)
	}
	if err := m.Disable(ctx, "echo"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.HandleRoute(ctx, site, in); ok || err != nil {
		t.Errorf("a switched-off plugin: ok %v, err %v", ok, err)
	}
}
