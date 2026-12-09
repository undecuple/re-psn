package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/appinstance"
)

var windowSettings = map[string]any{"mode": "play", "theme": "dark", "host_address": "127.0.0.1:36100"}

func windowHeaders(key string) map[string]string { return map[string]string{windowHeader: key} }

// An app the re-psn window started takes no action on the session token alone: every POST needs a window key it handed
// out, while reading the state stays open to the token. Play works from the window from start to finish.
func TestWindowOnlyAppNeedsAWindowKeyForEveryAction(t *testing.T) {
	f := serveUIWith(t, true)
	rec := &starts{}
	f.server.start = rec.start
	key, err := f.server.NewWindowKey()
	if err != nil || !appinstance.ValidWindowKey(key) || key == f.token || key == f.nonce {
		t.Fatal("window key", err)
	}
	b := callUI(t, f, f.token, "/api/settings", windowSettings, 403)
	if !strings.Contains(string(b), "re-psn window") {
		t.Fatalf("refusal %s", b)
	}
	for _, bad := range []string{strings.Repeat("0", 64), strings.ToUpper(key), key[:63], key + "0", "Bearer " + key, f.token, f.nonce} {
		callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 403, windowHeaders(bad))
	}
	// The key alone is no credential.
	callUIHeaders(t, f, "", "/api/settings", windowSettings, 401, windowHeaders(key))
	// Every action is refused before it is looked at, including Play, program changes, export and Stop app.
	for _, path := range []string{"/api/games/play", "/api/games/add", "/api/games/remove", "/api/games/use", "/api/servers/add", "/api/host/start", "/api/profile/export", "/api/profile/restore", "/api/grant", "/api/catalog", "/api/shutdown", "/api/no-such-action"} {
		callUI(t, f, f.token, path, map[string]any{}, 403)
	}
	var state State
	raw := callUI(t, f, f.token, "/api/state", nil, 200)
	if json.Unmarshal(raw, &state) != nil || !state.WindowOnly || bytes.Contains(raw, []byte(key)) {
		t.Fatal("state without the window key")
	}

	// From the window: settings, a saved server, a game and a confirmed Play.
	win := windowHeaders(key)
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, win)
	callUIHeaders(t, f, f.token, "/api/servers/add", map[string]string{"name": "Friends", "server": "play.example.org:36100", "status_url": ""}, 200, win)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 403)
	callUIHeaders(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 200, win)
	callUI(t, f, f.token, "/api/games/play", rowPlay(t, f, "G", prog), 403)
	var a playAnswer
	if json.Unmarshal(callUIHeaders(t, f, f.token, "/api/games/play", rowPlay(t, f, "G", prog), 200, win), &a) != nil || a.Confirm == "" {
		t.Fatalf("first Play from the window: %+v", a)
	}
	confirmed := rowPlay(t, f, "G", prog)
	confirmed["confirm"] = a.Confirm
	// A confirmation token taken from the window's answer is still not enough without the key.
	callUI(t, f, f.token, "/api/games/play", confirmed, 403)
	if rec.count() != 0 {
		t.Fatal("a request without the window key started a program")
	}
	callUIHeaders(t, f, f.token, "/api/games/play", confirmed, 200, win)
	if rec.count() != 1 || rec.last().Program != prog {
		t.Fatalf("confirmed Play from the window started %d", rec.count())
	}
}

// An app started without the window (a browser tab) keeps the token-only rules; a window opened onto it later works too.
func TestBrowserStartedAppKeepsTokenOnlyActions(t *testing.T) {
	f := serveUI(t)
	callUI(t, f, f.token, "/api/settings", windowSettings, 200)
	var state State
	if json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &state) != nil || state.WindowOnly {
		t.Fatal("a browser-started app says it is window only")
	}
	key, err := f.server.NewWindowKey()
	if err != nil {
		t.Fatal(err)
	}
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, windowHeaders(key))
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, windowHeaders(strings.Repeat("0", 64)))
}

func TestWindowKeysAreBoundedOldestFirst(t *testing.T) {
	f := serveUIWith(t, true)
	seen := map[string]bool{}
	var keys []string
	for i := 0; i < maxWindowKeys+1; i++ {
		k, err := f.server.NewWindowKey()
		if err != nil || seen[k] {
			t.Fatal("window key", i, err)
		}
		seen[k] = true
		keys = append(keys, k)
	}
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 403, windowHeaders(keys[0]))
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, windowHeaders(keys[1]))
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, windowHeaders(keys[maxWindowKeys]))
}

// A window opened onto the running app gets its own key through the reopen exchange, under its own proof domains; a
// request that asks for a key under the plain domain, or with any other value, is refused.
func TestReopenForAWindowHandsOutAnAuthenticatedKey(t *testing.T) {
	f := serveUIWith(t, true)
	config := filepath.Join(f.dir, "re-psn.ini")
	owner, yes, err := appinstance.Acquire(config)
	if err != nil || !yes {
		t.Fatal("instance lock", err)
	}
	defer owner.Close()
	if err := owner.Publish(f.server.Locator()); err != nil {
		t.Fatal(err)
	}
	peer, yes, err := appinstance.Acquire(config)
	if err != nil || yes {
		t.Fatal("second instance became owner", err)
	}
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	profile, binary := filepath.Join(f.dir, "profile"), filepath.Join(f.dir, "missing-server")
	link, key, err := peer.ReopenWindow(ctx, profile, binary, "")
	if err != nil || !appinstance.ValidWindowKey(key) || strings.Contains(link, key) {
		t.Fatal("window reopen", err)
	}
	callUI(t, f, strings.TrimPrefix(link[strings.Index(link, "#"):], "#token="), "/api/open", struct{}{}, 200)
	callUIHeaders(t, f, f.token, "/api/settings", windowSettings, 200, windowHeaders(key))
	// A plain reopen (a browser tab onto the window's app) gets a launch link and no key.
	if _, err := peer.Reopen(ctx, profile, binary); err != nil {
		t.Fatal("plain reopen", err)
	}
	callUI(t, f, f.token, "/api/settings", windowSettings, 403)

	challenge := strings.Repeat("c", 64)
	for _, tc := range []struct{ window, domain string }{{"1", "request"}, {"yes", appinstance.WindowRequestDomain}, {"true", "request"}} {
		body, _ := json.Marshal(map[string]string{"challenge": challenge, "proof": appinstance.Proof(f.server.reopenKey, tc.domain, challenge), "window": tc.window})
		req, _ := http.NewRequest("POST", f.origin+"/api/reopen", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("window %q under %q: status %d", tc.window, tc.domain, res.StatusCode)
		}
	}
}
