package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/client"
	"github.com/undecuple/re-psn/app/internal/history"
	"github.com/undecuple/re-psn/app/internal/servers"
	"github.com/undecuple/re-psn/app/internal/tui"
)

// fakeFetch answers every query as reachable (or as an error for addresses in fail) and records what it was asked.
type fakeFetch struct {
	mu            sync.Mutex
	queries       []tui.Query
	inflight, max int32
	hold          time.Duration
	fail          map[string]bool
	boom          map[string]bool // these addresses make the fetcher panic
}

func (f *fakeFetch) Fetch(ctx context.Context, q tui.Query) (tui.Snapshot, error) {
	n := atomic.AddInt32(&f.inflight, 1)
	defer atomic.AddInt32(&f.inflight, -1)
	f.mu.Lock()
	f.queries = append(f.queries, q)
	if n > f.max {
		f.max = n
	}
	f.mu.Unlock()
	if f.boom[q.Server] {
		panic("fetcher bug")
	}
	select {
	case <-time.After(f.hold):
	case <-ctx.Done():
		return tui.Snapshot{}, ctx.Err()
	}
	if f.fail[q.Server] {
		return tui.Snapshot{}, errors.New("down")
	}
	return tui.Snapshot{Rooms: client.RoomList{Rooms: make([]client.RoomInfo, 2)}, RTT: 3 * time.Millisecond}, nil
}

func serverState(t *testing.T, f fixture) ServerList {
	t.Helper()
	var st State
	if err := json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &st); err != nil {
		t.Fatal(err)
	}
	return st.Servers
}

func addServer(t *testing.T, f fixture, name, server, statusURL string, want int) {
	t.Helper()
	callUI(t, f, f.token, "/api/servers/add", map[string]string{"name": name, "server": server, "status_url": statusURL}, want)
}

func TestServerListAddRemoveAndPersist(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	if l := serverState(t, f); len(l.Entries) != 0 || l.Error != "" || l.Max != servers.MaxEntries {
		t.Fatalf("a new app must start with an empty list: %+v", l)
	}
	addServer(t, f, "Alice", "Play.Example.org:36100", "", 200)
	addServer(t, f, "Bob <img src=x onerror=alert(1)>", "10.0.0.2:36100", "https://10.0.0.2/status", 200)
	addServer(t, f, "again", "play.example.org:36100", "", 400)
	addServer(t, f, "", "h:1", "", 400)
	addServer(t, f, "x", "no-port", "", 400)
	addServer(t, f, "x", "h:1", "https://u:p@h/s", 400)
	l := serverState(t, f)
	if len(l.Entries) != 2 || l.Entries[0].Server != "play.example.org:36100" || l.Entries[0].Local || !l.Entries[1].Local {
		t.Fatalf("wrong list: %+v", l.Entries)
	}
	if l.Entries[1].Name != "Bob <img src=x onerror=alert(1)>" || l.Entries[0].Check.Status != "unchecked" {
		t.Errorf("name or check state altered: %+v", l.Entries)
	}
	path := servers.PathFor(f.server.opts.ConfigPath)
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("servers.json mode %v, err %v; want 0600", st.Mode().Perm(), err)
		}
	}
	callUI(t, f, f.token, "/api/servers/remove", map[string]string{"server": "PLAY.example.org:36100"}, 200)
	callUI(t, f, f.token, "/api/servers/remove", map[string]string{"server": "play.example.org:36100"}, 400)
	// A new app instance reads the same list back.
	if again := newServerStore(f.server.opts.ConfigPath).view(); len(again.Entries) != 1 || again.Entries[0].Server != "10.0.0.2:36100" {
		t.Errorf("not persisted: %+v", again.Entries)
	}
}

func TestEditKeepsOrDropsPartner(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{}
	f.server.fetch = ff
	p := f.server.servers.partners
	p.store.mu.Lock()
	// TestServeStartsPartnerPoller checks that Serve polls; this fake only keeps the test off the network.
	p.fetch = func(context.Context, string) (tui.PartnerFeed, error) { return tui.PartnerFeed{}, nil }
	p.store.mu.Unlock()
	e := servers.Entry{Name: "Watch", Server: "play.example.org:36100", StatusURL: "https://play.example.org/status", Partner: true}
	callUI(t, f, f.token, "/api/servers/add", e, 200)
	check := func(want servers.Entry) {
		t.Helper()
		if rows := serverState(t, f).Entries; len(rows) != 1 || rows[0].Entry != want || rows[0].Check.Status != "unchecked" {
			t.Fatalf("list has %+v, want %+v without a check", rows, want)
		}
		if rows := newServerStore(f.server.opts.ConfigPath).view().Entries; len(rows) != 1 || rows[0].Entry != want {
			t.Fatalf("reloaded %+v, want %+v", rows, want)
		}
	}
	check(e)
	edit := map[string]any{
		"replace": serverRef{Server: e.Server, StatusURL: e.StatusURL},
		"name":    "Renamed", "server": e.Server, "status_url": "https://play.example.org/new-status",
	}
	callUI(t, f, f.token, "/api/servers/add", edit, 200)
	e.Name, e.StatusURL = "Renamed", "https://play.example.org/new-status"
	check(e)

	edit["replace"] = serverRef{Server: e.Server, StatusURL: e.StatusURL}
	edit["status_url"] = "http://play.example.org/new-status"
	// Without a partner field the edit keeps watching on, so a public HTTP status URL is refused too.
	if b := callUI(t, f, f.token, "/api/servers/add", edit, 400); !strings.Contains(string(b), "requires an HTTPS status URL") {
		t.Errorf("want a plain HTTPS requirement when the kept choice is on, got %s", b)
	}
	check(e)
	edit["partner"] = true
	b := callUI(t, f, f.token, "/api/servers/add", edit, 400)
	if !strings.Contains(string(b), "requires an HTTPS status URL") {
		t.Errorf("want a plain HTTPS requirement, got %s", b)
	}
	check(e)
	edit["partner"] = false
	callUI(t, f, f.token, "/api/servers/add", edit, 200)
	e.StatusURL, e.Partner = "http://play.example.org/new-status", false
	check(e)
	if len(ff.queries) != 0 {
		t.Errorf("adding or editing ran %d manual checks", len(ff.queries))
	}
}

func TestServerListNeedsTokenAndPlayRole(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "host", nil)
	addServer(t, f, "Alice", "h:1", "", 403)
	callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 403)
	saveRole(t, f, "play", nil)
	callUI(t, f, "not-the-token", "/api/servers/add", map[string]string{"name": "x", "server": "h:1"}, 401)
	if l := serverState(t, f); len(l.Entries) != 0 {
		t.Errorf("a refused request changed the list: %+v", l.Entries)
	}
}

func TestServerCheckNeverSendsThePlayToken(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{fail: map[string]bool{"down.example.org:1": true}}
	f.server.fetch = ff
	f.server.mu.Lock()
	f.server.file.StatusTokenFile = "/private/play.token"
	f.server.mu.Unlock()
	addServer(t, f, "Up", "up.example.org:1", "https://up.example.org/status", 200)
	addServer(t, f, "Down", "down.example.org:1", "", 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": "up.example.org:1", "status_url": "https://up.example.org/status"}, 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": "down.example.org:1"}, 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": "other.example.org:1"}, 400)
	l := serverState(t, f)
	if l.Entries[0].Check.Status != "reachable" || l.Entries[0].Check.Rooms != 2 || l.Entries[1].Check.Status != "unavailable" {
		t.Errorf("wrong results: %+v", l.Entries)
	}
	if len(ff.queries) != 2 {
		t.Fatalf("want 2 queries, got %d", len(ff.queries))
	}
	for _, q := range ff.queries {
		if q.StatusTokenFile != "" {
			t.Errorf("the Play status token file was sent to a saved server: %+v", q)
		}
	}
	// Results are in memory only and go with the entry.
	callUI(t, f, f.token, "/api/servers/remove", map[string]string{"server": "up.example.org:1", "status_url": "https://up.example.org/status"}, 200)
	addServer(t, f, "Up", "up.example.org:1", "https://up.example.org/status", 200)
	if c := serverState(t, f).Entries[1].Check.Status; c != "unchecked" {
		t.Errorf("a removed entry's result came back: %q", c)
	}
}

func TestServerCheckAllIsBounded(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{hold: 40 * time.Millisecond, fail: map[string]bool{"h3:1": true}}
	f.server.fetch = ff
	for i := 0; i < 12; i++ {
		addServer(t, f, "s", "h"+strconv.Itoa(i)+":1", "", 200)
	}
	callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 200)
	if ff.max > checkParallel || ff.max < 2 {
		t.Errorf("%d checks ran at once; want 2 to %d", ff.max, checkParallel)
	}
	if len(ff.queries) != 12 {
		t.Errorf("%d checks ran, want 12", len(ff.queries))
	}
	reach, down := 0, 0
	for _, e := range serverState(t, f).Entries {
		switch e.Check.Status {
		case "reachable":
			reach++
		case "unavailable":
			down++
		}
	}
	if reach != 11 || down != 1 {
		t.Errorf("%d reachable, %d unavailable; want 11 and 1", reach, down)
	}
}

func TestServerCheckAllCannotOverlap(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{hold: 600 * time.Millisecond}
	f.server.fetch = ff
	addServer(t, f, "s", "h:1", "", 200)
	done := make(chan struct{})
	go func() { callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 200); close(done) }()
	time.Sleep(150 * time.Millisecond)
	callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 409)
	<-done
	if len(ff.queries) != 1 {
		t.Errorf("%d checks ran, want 1", len(ff.queries))
	}
}

func TestServerUseSetsPlayTargetAndForgetsToken(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", map[string]any{"server": "old.example.org:1", "status_url": "https://old.example.org/status"})
	f.server.mu.Lock()
	f.server.file.StatusTokenFile = "/private/play.token"
	f.server.mu.Unlock()
	addServer(t, f, "Same URL", "new.example.org:1", "https://old.example.org/status", 200)
	addServer(t, f, "New URL", "new.example.org:2", "https://new.example.org/status", 200)
	addServer(t, f, "No URL", "new.example.org:3", "", 200)
	use := func(server, statusURL string) {
		callUI(t, f, f.token, "/api/servers/use", map[string]string{"server": server, "status_url": statusURL}, 200)
	}
	use("new.example.org:1", "https://old.example.org/status")
	if v := f.server.file.Settings; v.Server != "new.example.org:1" || v.StatusURL != "https://old.example.org/status" || v.StatusTokenFile == "" {
		t.Errorf("an unchanged status URL must keep its token file: %+v", v)
	}
	use("new.example.org:2", "https://new.example.org/status")
	if v := f.server.file.Settings; v.Server != "new.example.org:2" || v.StatusTokenFile != "" {
		t.Errorf("a new status URL must forget the token file: %+v", v)
	}
	use("new.example.org:3", "")
	if v := f.server.file.Settings; v.Server != "new.example.org:3" || v.StatusURL != "" {
		t.Errorf("the status URL was not cleared: %+v", v)
	}
	// The choice reached the settings file, and the old Play result is gone.
	if b, err := os.ReadFile(f.server.opts.ConfigPath); err != nil || !strings.Contains(string(b), "new.example.org:3") {
		t.Errorf("settings file: %v %q", err, b)
	}
	if p := f.server.state().Play; p.Status != "unchecked" {
		t.Errorf("play status %q after Use, want unchecked", p.Status)
	}
	callUI(t, f, f.token, "/api/servers/use", map[string]string{"server": "nowhere.example.org:1"}, 400)
}

func TestServerExportIsTheFileFormat(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Alice", "a.example.org:1", "", 200)
	b := callUI(t, f, f.token, "/api/servers/export", map[string]string{}, 200)
	l, err := servers.Parse(strings.NewReader(string(b)))
	if err != nil || len(l.Entries) != 1 || l.Entries[0].Name != "Alice" {
		t.Fatalf("export is not a valid list: %v %q", err, b)
	}
	if strings.Contains(string(b), "token") {
		t.Errorf("an export must carry no token: %q", b)
	}
}

func TestCorruptServerFileIsKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const junk = `{"version": 1, "servers": [ nope`
	path := filepath.Join(dir, servers.FileName)
	if err := os.WriteFile(path, []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newServerStore(filepath.Join(dir, "re-psn.ini"))
	if v := st.view(); v.Error == "" || len(v.Entries) != 0 {
		t.Fatalf("a corrupt file must show an error and no entries: %+v", v)
	}
	if err := st.edit(func(l *servers.List) error { return l.Add(servers.Entry{Name: "x", Server: "h:1"}) }); err == nil {
		t.Error("a corrupt file was edited")
	}
	if b, _ := os.ReadFile(path); string(b) != junk {
		t.Errorf("the corrupt file was changed: %q", b)
	}
}

// A saved server that answers with a redirect is unavailable: the status reader does not follow it, so nothing is sent to
// the address it names.
func TestServerCheckDoesNotFollowRedirects(t *testing.T) {
	var hit atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit.Add(1) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/stats", http.StatusFound)
	}))
	defer redirect.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := ln.Addr().String()
	ln.Close()
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Redirecting", dead, redirect.URL+"/status", 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": dead, "status_url": redirect.URL + "/status"}, 200)
	if c := serverState(t, f).Entries[0].Check; c.Status != "unavailable" {
		t.Errorf("status %q, want unavailable", c.Status)
	}
	if hit.Load() != 0 {
		t.Errorf("the redirect target was contacted %d times", hit.Load())
	}
}

// A batch can outlast the usual write limit; Check all extends its own deadline so the answer still arrives.
func TestServerCheckAllLongerThanTheWriteLimitStillAnswers(t *testing.T) {
	old := uiWriteTimeout
	uiWriteTimeout = 1 * time.Second
	t.Cleanup(func() { uiWriteTimeout = old })
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{hold: 700 * time.Millisecond}
	f.server.fetch = ff
	for i := 0; i < 8; i++ {
		addServer(t, f, "s", "h"+strconv.Itoa(i)+":1", "", 200)
	}
	start := time.Now()
	callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 200)
	if took := time.Since(start); took <= uiWriteTimeout {
		t.Fatalf("the batch took %v; the test needs one longer than the write limit", took)
	}
	for _, e := range serverState(t, f).Entries {
		if e.Check.Status != "reachable" {
			t.Errorf("%s: %q", e.Server, e.Check.Status)
		}
	}
}

func TestServerProbePanicIsUnavailable(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	f.server.fetch = &fakeFetch{boom: map[string]bool{"bad.example.org:1": true}}
	addServer(t, f, "Good", "good.example.org:1", "", 200)
	addServer(t, f, "Bad", "bad.example.org:1", "", 200)
	callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": "bad.example.org:1"}, 200)
	l := serverState(t, f)
	if l.Entries[0].Check.Status != "reachable" || l.Entries[1].Check.Status != "unavailable" {
		t.Errorf("wrong results after a panicking fetcher: %+v", l.Entries)
	}
}

// A probe whose caller went away says nothing about the server, so it must not replace an earlier result.
func TestCancelledProbeKeepsTheEarlierResult(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	f.server.fetch = &fakeFetch{}
	addServer(t, f, "Up", "up.example.org:1", "", 200)
	callUI(t, f, f.token, "/api/servers/check", map[string]string{"server": "up.example.org:1"}, 200)
	f.server.fetch = &fakeFetch{hold: time.Hour, fail: map[string]bool{"up.example.org:1": true}}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	f.server.probeAndRecord(ctx, servers.Entry{Name: "Up", Server: "up.example.org:1"})
	f.server.checkAll(ctx, []servers.Entry{{Name: "Up", Server: "up.example.org:1"}})
	if c := serverState(t, f).Entries[0].Check; c.Status != "reachable" {
		t.Errorf("a cancelled probe changed the result to %q", c.Status)
	}
}

const importFile = `{"version": 1, "servers": [{"name": "New one", "server": "new.example.org:1"}, {"name": "Same, other case", "server": "OLD.example.org:1"}, {"name": "Second", "server": "10.0.0.9:36100"}]}`

func TestServerImportPreviewsThenAddsAndContactsNothing(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{}
	f.server.fetch = ff
	addServer(t, f, "Old", "old.example.org:1", "", 200)
	before, _ := os.ReadFile(servers.PathFor(f.server.opts.ConfigPath))
	var p map[string]int
	if err := json.Unmarshal(callUI(t, f, f.token, "/api/servers/preview", map[string]string{"file": importFile}, 200), &p); err != nil || p["total"] != 3 || p["add"] != 2 || p["skip"] != 1 {
		t.Fatalf("preview %v %v; want total 3, add 2, skip 1", p, err)
	}
	if after, _ := os.ReadFile(servers.PathFor(f.server.opts.ConfigPath)); string(after) != string(before) || len(serverState(t, f).Entries) != 1 {
		t.Error("a preview changed the list")
	}
	callUI(t, f, f.token, "/api/servers/import", map[string]string{"file": importFile}, 200)
	l := serverState(t, f)
	if len(l.Entries) != 3 || !l.Entries[2].Local {
		t.Fatalf("wrong list after import: %+v", l.Entries)
	}
	for _, e := range l.Entries[1:] {
		if e.Check.Status != "unchecked" {
			t.Errorf("an imported entry was checked: %+v", e)
		}
	}
	if len(ff.queries) != 0 {
		t.Errorf("import and preview contacted %d servers; want none", len(ff.queries))
	}
	callUI(t, f, f.token, "/api/servers/import", map[string]string{"file": importFile}, 400) // nothing new left
}

func TestImportClearsPartner(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	ff := &fakeFetch{}
	f.server.fetch = ff
	const file = `{"version":2,"servers":[{"name":"Watch","server":"play.example.org:36100","status_url":"https://play.example.org/status","partner":true}]}`
	request := map[string]string{"file": file}
	var preview map[string]int
	if err := json.Unmarshal(callUI(t, f, f.token, "/api/servers/preview", request, 200), &preview); err != nil || preview["add"] != 1 {
		t.Fatalf("preview %v, %v; want one addition", preview, err)
	}
	callUI(t, f, f.token, "/api/servers/import", request, 200)
	if rows := serverState(t, f).Entries; len(rows) != 1 || rows[0].Partner || rows[0].Check.Status != "unchecked" {
		t.Fatalf("imported rows %+v, want one unchecked entry with watching off", rows)
	}
	b, err := os.ReadFile(servers.PathFor(f.server.opts.ConfigPath))
	if err != nil || !strings.Contains(string(b), `"version": 1`) || strings.Contains(string(b), `"partner"`) {
		t.Fatalf("saved list %s, %v; want version 1 with watching off", b, err)
	}
	if len(ff.queries) != 0 {
		t.Errorf("import and preview contacted %d servers", len(ff.queries))
	}
}

func TestServerImportRefusesBadFilesAndChangesNothing(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Old", "old.example.org:1", "", 200)
	bad := []string{``, `nope`, `{"version": 3, "servers": []}`, `{"version": 1, "servers": [{"name":"a","server":"h:1","token_file":"/x"}]}`,
		`{"version": 1, "servers": [{"name":"a","server":"h:1","status_url":"https://u:p@h/s"}]}`,
		`{"version": 1, "servers": [{"name":"a","server":"h:1"},{"name":"b","server":"H:1"}]}`,
		`{"version": 1, "servers": []} trailing`, `{"version": 1, "servers": [], "pad": "` + strings.Repeat("x", servers.MaxFileBytes) + `"}`}
	for _, file := range bad {
		callUI(t, f, f.token, "/api/servers/preview", map[string]string{"file": file}, 400)
		callUI(t, f, f.token, "/api/servers/import", map[string]string{"file": file}, 400)
	}
	if l := serverState(t, f); len(l.Entries) != 1 {
		t.Errorf("a refused file changed the list: %+v", l.Entries)
	}
	saveRole(t, f, "host", nil)
	callUI(t, f, f.token, "/api/servers/import", map[string]string{"file": importFile}, 403)
}

func TestServerImportStopsAtTheCap(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	for i := 0; i < servers.MaxEntries-1; i++ {
		addServer(t, f, "s", "h"+strconv.Itoa(i)+":1", "", 200)
	}
	var p map[string]int
	_ = json.Unmarshal(callUI(t, f, f.token, "/api/servers/preview", map[string]string{"file": importFile}, 200), &p)
	if p["add"] != 1 || p["skip"] != 2 {
		t.Fatalf("preview %v; want add 1, skip 2 with one place left", p)
	}
	callUI(t, f, f.token, "/api/servers/import", map[string]string{"file": importFile}, 200)
	if n := len(serverState(t, f).Entries); n != servers.MaxEntries {
		t.Errorf("%d entries, want %d", n, servers.MaxEntries)
	}
}

func TestCheckAppendsHistory(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	if err := st.edit(func(l *servers.List) error { return l.Add(e) }); err != nil {
		t.Fatal(err)
	}
	key := servers.Key(e)
	st.record(key, Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 37.6, Rooms: 3})
	st.record(key, Check{Status: "unavailable", CheckedAt: time.Now().UnixMilli()})
	st.record(key, Check{Status: "unchecked"})
	st.record("other\n", Check{Status: "reachable", CheckedAt: time.Now().UnixMilli()})
	st.flush()
	back, err := history.Load(history.PathFor(st.path))
	if err != nil {
		t.Fatal(err)
	}
	got := back.Samples(key)
	if len(got) != 2 || got[0].MS != 38 || got[0].Rooms != 3 || got[1].Status != history.Unavailable || back.Len() != 1 {
		t.Fatalf("samples %+v", got)
	}
}

func TestRenameKeepsHistory(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.edit(func(l *servers.List) error { l.Entries[0].Name = "B"; return nil })
	if len(st.hist.Samples(servers.Key(e))) != 1 {
		t.Fatal("rename lost history")
	}
}

func TestAddressEditDropsHistory(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.flush()
	st.edit(func(l *servers.List) error { l.Entries[0].Server = "10.0.0.3:36100"; return nil })
	back, err := history.Load(history.PathFor(st.path))
	if err != nil || back.Len() != 0 || st.hist.Len() != 0 {
		t.Fatalf("history kept: %v %d", err, back.Len())
	}
}

func TestRemoveServerPrunesHistory(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	a, b := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}, servers.Entry{Name: "B", Server: "10.0.0.3:36100"}
	st.edit(func(l *servers.List) error { l.Add(a); return l.Add(b) })
	for _, e := range []servers.Entry{a, b} {
		st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	}
	st.flush()
	st.edit(func(l *servers.List) error { l.Remove(servers.Key(a)); return nil })
	back, _ := history.Load(history.PathFor(st.path))
	if back.Len() != 1 || len(back.Samples(servers.Key(b))) != 1 {
		t.Fatalf("history after remove: %d", back.Len())
	}
}

func TestHistoryFailureDoesNotFailCheck(t *testing.T) {
	dir := t.TempDir()
	st := newServerStore(filepath.Join(dir, "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	var calls int
	st.save = func(string, []byte) error { calls++; return errors.New("disk full") }
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.flush()
	if calls != 1 {
		t.Fatalf("the save was attempted %d times, want 1", calls)
	}
	if v := st.view(); v.Entries[0].Check.Status != "reachable" || len(st.hist.Samples(servers.Key(e))) != 1 {
		t.Fatal("check or memory copy lost")
	}
	st.flush() // still marked unsaved, so the next flush tries again
	if calls != 2 {
		t.Fatalf("a failed save was not retried: %d calls", calls)
	}
	// A real failure too: a folder where the file belongs.
	st.save = history.WriteFile
	os.Mkdir(st.histPath, 0o700)
	os.WriteFile(filepath.Join(st.histPath, "x"), nil, 0o600)
	st.flush()
	if st.view().Entries[0].Check.Status != "reachable" {
		t.Fatal("check lost")
	}
}

func TestCheckAllWritesOnce(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	f.server.fetch = &fakeFetch{}
	var entries []servers.Entry
	for i := 0; i < 5; i++ {
		e := servers.Entry{Name: "s", Server: "h" + strconv.Itoa(i) + ".example.org:1"}
		addServer(t, f, e.Name, e.Server, "", 200)
		entries = append(entries, e)
	}
	var mu sync.Mutex
	var saves int
	f.server.servers.save = func(path string, b []byte) error {
		mu.Lock()
		saves++
		mu.Unlock()
		return history.WriteFile(path, b)
	}
	f.server.checkAll(context.Background(), entries)
	mu.Lock()
	n := saves
	mu.Unlock()
	if n != 1 {
		t.Fatalf("a batch of %d checks saved the history %d times, want 1", len(entries), n)
	}
	if got := f.server.servers.hist.Len(); got != 5 {
		t.Fatalf("%d servers have history", got)
	}
}

func TestCancelledProbeAddsNothing(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	var saves int
	st.save = func(string, []byte) error { saves++; return nil }
	s := &Server{servers: st, fetch: &fakeFetch{hold: time.Hour}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, record := s.probe(ctx, e); record {
		t.Fatal("a cancelled probe asked to be recorded")
	}
	s.probeAndRecord(ctx, e)
	if n := len(st.hist.Samples(servers.Key(e))); n != 0 || st.hist.Len() != 0 || saves != 0 {
		t.Fatalf("a cancelled probe left %d samples, %d servers, %d saves", n, st.hist.Len(), saves)
	}
}

func TestImportReplacesPrunes(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	a, b, c := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}, servers.Entry{Name: "B", Server: "10.0.0.3:36100"}, servers.Entry{Name: "C", Server: "10.0.0.4:36100"}
	st.edit(func(l *servers.List) error { l.Add(a); return l.Add(b) })
	for _, e := range []servers.Entry{a, b} {
		st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	}
	st.flush()
	// A replacing import keeps B and brings C; A is gone.
	if err := st.edit(func(l *servers.List) error { l.Entries = []servers.Entry{b, c}; return nil }); err != nil {
		t.Fatal(err)
	}
	back, err := history.Load(history.PathFor(st.path))
	if err != nil || back.Len() != 1 || len(back.Samples(servers.Key(b))) != 1 || len(back.Samples(servers.Key(a))) != 0 {
		t.Fatalf("history after replace: %v %d", err, back.Len())
	}
}

func TestHistoryWriteNeverGoesBackwards(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	var wrote []int
	st.save = func(_ string, b []byte) error { wrote = append(wrote, len(b)); return nil }
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.flush()
	st.histWritten = st.histSeq + 10 // pretend a newer snapshot is already on disk
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 6})
	st.flush()
	if len(wrote) != 1 {
		t.Fatalf("an older snapshot was written over a newer one: %v", wrote)
	}
	// The write waits on the disk, never on the state snapshot.
	st.histWritten = 0
	gate, started := make(chan struct{}), make(chan struct{})
	st.save = func(string, []byte) error { close(started); <-gate; return nil }
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 7})
	done := make(chan struct{})
	go func() { st.flush(); close(done) }()
	<-started
	viewed := make(chan struct{})
	go func() { st.view(); close(viewed) }()
	select {
	case <-viewed:
	case <-time.After(5 * time.Second):
		t.Fatal("view waited on the history write")
	}
	close(gate)
	<-done
}

func TestBadHistoryFileTurnsHistoryOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "check-history.json")
	os.WriteFile(path, []byte(`{"version":9,"servers":[]}`), 0o600)
	st := newServerStore(filepath.Join(dir, "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.flush()
	if b, _ := os.ReadFile(path); string(b) != `{"version":9,"servers":[]}` || st.hist != nil || st.view().Entries[0].Check.Status != "reachable" {
		t.Fatal("bad history file was touched or broke the check")
	}
}

func TestReachableWithoutRoomListStoresNoRooms(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	if err := st.edit(func(l *servers.List) error { return l.Add(e) }); err != nil {
		t.Fatal(err)
	}
	key := servers.Key(e)
	st.record(key, Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 4, NoRoomList: true})
	st.record(key, Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 4, Rooms: 0})
	got := st.hist.Samples(key)
	if len(got) != 2 || got[0].Rooms != history.NoRooms || got[1].Rooms != 0 {
		t.Fatalf("samples %+v", got)
	}
}

func TestProbeWithoutRoomsIsNoRoomList(t *testing.T) {
	srv := &Server{fetch: emptyRooms{}}
	c, ok := srv.probe(context.Background(), servers.Entry{Server: "10.0.0.2:36100"})
	if !ok || c.Status != "reachable" || !c.NoRoomList {
		t.Fatalf("%+v", c)
	}
}

type emptyRooms struct{}

func (emptyRooms) Fetch(context.Context, tui.Query) (tui.Snapshot, error) {
	return tui.Snapshot{RTT: time.Millisecond}, nil
}

func TestStaleHistoryKeysPrunedAtLoad(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "re-psn.ini")
	live := servers.Entry{Name: "A", Server: "10.0.0.2:36100"}
	if err := servers.Save(servers.PathFor(cfg), &servers.List{Entries: []servers.Entry{live}}); err != nil {
		t.Fatal(err)
	}
	old := &history.Store{}
	now := time.Now().Add(-time.Minute).Unix()
	for i := 0; i < history.MaxServers; i++ {
		old.Add("stale"+strconv.Itoa(i), history.Sample{Time: now, Status: history.Reachable, MS: 5, Rooms: 1})
	}
	if err := history.Save(history.PathFor(cfg), old); err != nil {
		t.Fatal(err)
	}
	st := newServerStore(cfg)
	if st.hist.Len() != 0 {
		t.Fatalf("stale keys kept: %d", st.hist.Len())
	}
	back, err := history.Load(history.PathFor(cfg))
	if err != nil || back.Len() != 0 {
		t.Fatalf("not written: %v %d", err, back.Len())
	}
	st.record(servers.Key(live), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 3})
	if len(st.hist.Samples(servers.Key(live))) != 1 {
		t.Fatal("Add never recorded")
	}
	// A matching file is not rewritten.
	st.flush()
	before, _ := os.Stat(history.PathFor(cfg))
	time.Sleep(10 * time.Millisecond)
	newServerStore(cfg)
	after, _ := os.Stat(history.PathFor(cfg))
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("file rewritten with nothing pruned")
	}
}

func TestHistorySummaryInRow(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	a, b := servers.Entry{Name: "A", Server: "a.example.org:36100"}, servers.Entry{Name: "B", Server: "b.example.org:36100", StatusURL: "https://b.example.org/status"}
	if err := st.edit(func(l *servers.List) error { l.Add(a); return l.Add(b) }); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for _, c := range []Check{
		{Status: "reachable", CheckedAt: now - 2000, RoundTripMS: 240.4, Rooms: 1},
		{Status: "unavailable", CheckedAt: now - 1000},
		{Status: "reachable", CheckedAt: now, RoundTripMS: 17.6, Rooms: 2},
	} {
		st.record(servers.Key(a), c)
	}
	v := st.view()
	h := v.Entries[0].History
	if h.Checks != 3 || h.Reachable != 2 || h.BestMS != 18 || h.WorstMS != 240 || h.LastAt != now/1000*1000 {
		t.Fatalf("summary %+v", h)
	}
	if want := [][2]int{{1, 240}, {0, 0}, {1, 18}}; len(h.Last) != 3 || h.Last[0] != want[0] || h.Last[1] != want[1] || h.Last[2] != want[2] {
		t.Fatalf("last %v, want oldest first %v", h.Last, want)
	}
	// Up to MaxSamples, oldest dropped.
	for i := 0; i < history.MaxSamples+3; i++ {
		st.record(servers.Key(a), Check{Status: "reachable", CheckedAt: now, RoundTripMS: float64(i + 1)})
	}
	if h := st.view().Entries[0].History; h.Checks != history.MaxSamples || len(h.Last) != history.MaxSamples || h.Last[0][1] != 4 {
		t.Fatalf("capped summary %+v", h)
	}
	// No history: zeros and an empty list, never null.
	empty := st.view().Entries[1].History
	if empty.Checks != 0 || empty.LastAt != 0 || empty.BestMS != 0 || empty.Last == nil {
		t.Fatalf("empty summary %+v", empty)
	}
	raw, err := json.Marshal(st.view())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"history":{"checks":0,"reachable":0,"best_ms":0,"worst_ms":0,"last_at":0,"last":[]}`) {
		t.Fatalf("empty history JSON: %s", raw)
	}
	// The summary itself carries no address or status URL.
	for _, row := range st.view().Entries {
		hb, _ := json.Marshal(row.History)
		if strings.Contains(string(hb), "example") || strings.Contains(string(hb), "status") {
			t.Fatalf("summary names the server: %s", hb)
		}
	}
	if st.view().HistoryError != "" {
		t.Fatal("working history reported as a problem")
	}
}

func TestHistorySummaryWhenHistoryIsOff(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, history.FileName), []byte(`{"version":9,"servers":[]}`), 0o600)
	st := newServerStore(filepath.Join(dir, "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "a.example.org:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	v := st.view()
	if v.Entries[0].History.Checks != 0 || v.Entries[0].History.Last == nil || !strings.Contains(v.HistoryError, "newer app") {
		t.Fatalf("%+v", v)
	}
	if err := st.clearHistory(true, ""); err == nil || !strings.Contains(err.Error(), "newer app") {
		t.Fatalf("clear with history off: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, history.FileName)); string(b) != `{"version":9,"servers":[]}` {
		t.Fatal("clear touched a newer file")
	}
}

func TestClearHistoryRoute(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	f.server.fetch = &fakeFetch{}
	addServer(t, f, "A", "a.example.org:36100", "", 200)
	addServer(t, f, "B", "b.example.org:36100", "https://b.example.org/status", 200)
	for i := 0; i < 2; i++ {
		callUI(t, f, f.token, "/api/servers/check-all", map[string]string{}, 200)
	}
	listPath := servers.PathFor(f.server.opts.ConfigPath)
	histPath := history.PathFor(f.server.opts.ConfigPath)
	listBefore, err := os.ReadFile(listPath)
	if err != nil {
		t.Fatal(err)
	}
	listInfo, _ := os.Stat(listPath)
	histBefore, _ := os.ReadFile(histPath)
	keyA := servers.Key(servers.Entry{Server: "a.example.org:36100"})
	keyB := servers.Key(servers.Entry{Server: "b.example.org:36100", StatusURL: "https://b.example.org/status"})
	var saves int32
	f.server.servers.save = func(path string, b []byte) error { atomic.AddInt32(&saves, 1); return history.WriteFile(path, b) }

	// Without the private session, or in the Host role, nothing is cleared.
	callUI(t, f, "", "/api/servers/clear-history", map[string]any{"all": true}, 401)
	callUI(t, f, "not-the-token", "/api/servers/clear-history", map[string]any{"all": true}, 401)
	saveRole(t, f, "host", nil)
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"all": true}, 403)
	saveRole(t, f, "play", nil)
	// Bodies that name neither, both, or a server not in the list are refused.
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{}, 400)
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"all": true, "server": "a.example.org:36100"}, 400)
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"server": "c.example.org:36100"}, 400)
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"all": true, "extra": 1}, 400)
	if b, _ := os.ReadFile(histPath); string(b) != string(histBefore) || atomic.LoadInt32(&saves) != 0 {
		t.Fatal("a refused request changed the history")
	}
	if l := serverState(t, f); l.Entries[0].History.Checks != 2 || l.Entries[1].History.Checks != 2 {
		t.Fatalf("history before clear: %+v", l.Entries)
	}

	// One server, named the way the row actions name it (upper case is the same server).
	var st State
	if err := json.Unmarshal(callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"server": "A.example.org:36100"}, 200), &st); err != nil {
		t.Fatal(err)
	}
	if st.Servers.Entries[0].History.Checks != 0 || st.Servers.Entries[1].History.Checks != 2 || st.Servers.Entries[0].Check.Status != "reachable" {
		t.Fatalf("after clearing one: %+v", st.Servers.Entries)
	}
	back, err := history.Load(histPath)
	if err != nil || back.Len() != 1 || len(back.Samples(keyA)) != 0 || len(back.Samples(keyB)) != 2 || atomic.LoadInt32(&saves) != 1 {
		t.Fatalf("file after clearing one: %v len %d saves %d", err, back.Len(), saves)
	}
	// Clearing a server with no history left writes nothing.
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"server": "a.example.org:36100"}, 200)
	if atomic.LoadInt32(&saves) != 1 {
		t.Fatal("an empty clear rewrote the file")
	}

	// All servers.
	callUI(t, f, f.token, "/api/servers/clear-history", map[string]any{"all": true}, 200)
	back, err = history.Load(histPath)
	if err != nil || back.Len() != 0 || atomic.LoadInt32(&saves) != 2 {
		t.Fatalf("file after clearing all: %v len %d saves %d", err, back.Len(), saves)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(histPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("history mode after clear: %v", err)
		}
	}
	l := serverState(t, f)
	if len(l.Entries) != 2 || l.Entries[0].History.Checks != 0 || l.Entries[1].History.Checks != 0 {
		t.Fatalf("list after clearing all: %+v", l.Entries)
	}
	// servers.json is never touched.
	listAfter, _ := os.ReadFile(listPath)
	listInfoAfter, _ := os.Stat(listPath)
	if string(listAfter) != string(listBefore) || !listInfoAfter.ModTime().Equal(listInfo.ModTime()) {
		t.Fatal("clearing history rewrote servers.json")
	}
	// A new app instance reads the cleared history back.
	if again := newServerStore(f.server.opts.ConfigPath).view(); again.Entries[1].History.Checks != 0 {
		t.Fatal("cleared history came back")
	}
}

func TestClearHistoryFailedWriteIsReported(t *testing.T) {
	st := newServerStore(filepath.Join(t.TempDir(), "re-psn.ini"))
	e := servers.Entry{Name: "A", Server: "a.example.org:36100"}
	st.edit(func(l *servers.List) error { return l.Add(e) })
	st.record(servers.Key(e), Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: 5})
	st.flush()
	save := st.save
	st.save = func(string, []byte) error { return errors.New("disk full") }
	// The clear itself succeeds, so the route returns the new state; the panel says the save failed.
	if err := st.clearHistory(false, servers.Key(e)); err != nil {
		t.Fatalf("clear with a failed write: %v", err)
	}
	if st.hist.Len() != 0 || !st.histDirty {
		t.Fatal("memory not cleared or not marked for a retry")
	}
	v := st.view()
	if v.Entries[0].History.Checks != 0 || !strings.Contains(v.HistoryError, "could not be saved") || !strings.Contains(v.HistoryError, "tries again") {
		t.Fatalf("view after a failed write: %+v %q", v.Entries[0].History, v.HistoryError)
	}
	// The next successful save, from a later Check, writes the cleared history plus that Check and drops the note.
	st.save = save
	st.record(servers.Key(e), Check{Status: "unavailable", CheckedAt: time.Now().UnixMilli()})
	if err := st.flush(); err != nil {
		t.Fatal(err)
	}
	if v := st.view(); v.HistoryError != "" || v.Entries[0].History.Checks != 1 {
		t.Fatalf("view after a later save: %+v %q", v.Entries[0].History, v.HistoryError)
	}
	back, err := history.Load(st.histPath)
	if err != nil || len(back.Samples(servers.Key(e))) != 1 || back.Samples(servers.Key(e))[0].Status != history.Unavailable {
		t.Fatalf("file after a later save: %v", err)
	}
}
