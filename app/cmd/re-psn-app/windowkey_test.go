package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/appinstance"
)

func TestLaunchFileTextAddsTheWindowKeyLineOnlyForAWindow(t *testing.T) {
	if got := launchFileText("L", false, "K"); got != "L\n" {
		t.Fatalf("browser launch file %q", got)
	}
	if got := launchFileText("L", true, "K"); got != "L\nK\n" {
		t.Fatalf("window launch file %q", got)
	}
	if got := launchFileText("L", true, ""); got != "L\n\n" {
		t.Fatalf("window launch file without a key %q", got)
	}
}

func TestWindowFlagNeedsNoOpenAndAPrivateLaunchFile(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "private", "re-psn.ini")
	link := filepath.Join(root, "link.txt")
	for _, args := range [][]string{
		{"--window"},
		{"--window", "--no-open"},
		{"--window", "--url-file", link},
	} {
		var out, errs bytes.Buffer
		if code := runUI(append([]string{"--config", cfg}, args...), &out, &errs); code != 2 || !strings.Contains(errs.String(), "--window") {
			t.Fatalf("args %q code%d stderr%q", args, code, errs.String())
		}
		if _, err := os.Stat(link); !os.IsNotExist(err) {
			t.Fatal("a refused start wrote a launch link")
		}
	}
}

// waitLaunchFile waits for a launch file with lines complete lines and returns them.
func waitLaunchFile(t *testing.T, path string, lines int, errs *bytes.Buffer) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil && strings.Count(string(b), "\n") >= lines {
			return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		}
		if time.Now().After(deadline) {
			t.Fatal("app did not publish its launch file", errs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// uiCall makes one request to the app's page origin and returns its status and body.
func uiCall(t *testing.T, origin, auth, windowKey, path string, body any) (int, []byte) {
	t.Helper()
	var input io.Reader
	method := "GET"
	if body != nil {
		b, _ := json.Marshal(body)
		input, method = bytes.NewReader(b), "POST"
	}
	req, _ := http.NewRequest(method, origin+path, input)
	req.Header.Set("Origin", origin)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if windowKey != "" {
		req.Header.Set("X-Re-Psn-Window", windowKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, b
}

// The window's start writes the launch link and a window key; only requests with a key handed out by this app may act,
// and a second window onto the running app gets its own key through the authenticated reopen.
func TestWindowStartHandsOutKeysThatActionsNeed(t *testing.T) {
	old := uiStdin
	defer func() { uiStdin = old }()
	pr, pw := io.Pipe()
	uiStdin = pr
	root := t.TempDir()
	cfg := filepath.Join(root, "private", "re-psn.ini")
	if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(root, "first.txt")
	var out, errs bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runUI([]string{"--config", cfg, "--no-open", "--exit-with-parent", "--url-file", first, "--window"}, &out, &errs)
	}()
	defer func() {
		pw.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("app kept running after the parent pipe closed")
		}
	}()
	lines := waitLaunchFile(t, first, 2, &errs)
	if len(lines) != 2 || !appinstance.ValidWindowKey(lines[1]) {
		t.Fatalf("launch file %q", lines)
	}
	u, err := url.Parse(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	origin, key := "http://"+u.Host, lines[1]
	if strings.Contains(lines[0], key) {
		t.Fatal("the window key is in the launch link")
	}
	code, b := uiCall(t, origin, strings.TrimPrefix(u.Fragment, "token="), "", "/api/open", struct{}{})
	var opened struct {
		Token string `json:"token"`
	}
	if code != 200 || json.Unmarshal(b, &opened) != nil || opened.Token == "" {
		t.Fatal("launch exchange", code, string(b))
	}
	settings := map[string]any{"mode": "play", "theme": "dark", "host_address": "127.0.0.1:36100"}
	if code, b := uiCall(t, origin, opened.Token, "", "/api/settings", settings); code != 403 || !strings.Contains(string(b), "window") {
		t.Fatal("an action without the window key", code, string(b))
	}
	if code, _ := uiCall(t, origin, opened.Token, strings.Repeat("0", 64), "/api/settings", settings); code != 403 {
		t.Fatal("an action with a wrong window key", code)
	}
	if code, b := uiCall(t, origin, opened.Token, key, "/api/settings", settings); code != 200 {
		t.Fatal("an action with the window key", code, string(b))
	}
	if code, b := uiCall(t, origin, opened.Token, "", "/api/state", nil); code != 200 || !strings.Contains(string(b), `"window_only":true`) || strings.Contains(string(b), key) {
		t.Fatal("state without the window key", code)
	}

	// A second window onto the running app.
	second := filepath.Join(root, "second.txt")
	var out2, errs2 bytes.Buffer
	if code := runUI([]string{"--config", cfg, "--no-open", "--exit-with-parent", "--url-file", second, "--window"}, &out2, &errs2); code != 0 || !strings.Contains(out2.String(), "Opened the existing app") {
		t.Fatal("second window", code, out2.String(), errs2.String())
	}
	lines2 := waitLaunchFile(t, second, 2, &errs2)
	if len(lines2) != 2 || !appinstance.ValidWindowKey(lines2[1]) || lines2[1] == key || lines2[0] == lines[0] {
		t.Fatalf("second launch file %q", lines2)
	}
	if code, b := uiCall(t, origin, opened.Token, lines2[1], "/api/settings", settings); code != 200 {
		t.Fatal("an action with the second window key", code, string(b))
	}
	if code, b := uiCall(t, origin, opened.Token, key, "/api/settings", settings); code != 200 {
		t.Fatal("the first window lost its key", code, string(b))
	}
}
