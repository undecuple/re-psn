package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/undecuple/re-psn/app/internal/config"
)

func TestUIColoursRoundTrip(t *testing.T) {
	f := serveUI(t)
	ini := filepath.Join(f.dir, "re-psn.ini")
	read := func() State {
		var st State
		if err := json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := read()
	if st.Colours.Dark["background"] != "#101113" || st.Colours.Light["text"] != "#654735" || st.Colours.Defaults["light"]["bad"] != "#4f3829" {
		t.Fatalf("defaults %+v", st.Colours)
	}
	saveRole(t, f, "play", nil)
	body := map[string]any{
		"dark":  map[string]string{"background": "#000000", "text": "#FFFFFF", "muted": "bad", "accent": ""},
		"light": map[string]string{"surface": "#ffffff", "warn": "#7a4f00"},
	}
	callUI(t, f, f.token, "/api/colours", body, 200)
	st = read()
	if st.Colours.Dark["background"] != "#000000" || st.Colours.Dark["text"] != "#ffffff" || st.Colours.Dark["muted"] != "#7a837c" || st.Colours.Dark["accent"] != "#a7d8b0" || st.Colours.Light["surface"] != "#ffffff" {
		t.Fatalf("saved %+v", st.Colours)
	}
	b, err := os.ReadFile(ini)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(ini); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("settings file mode %v after saving colours, want 0600", st.Mode().Perm())
	}
	for _, want := range []string{"[colours]\n", "dark_background = #000000\n", "dark_text = #ffffff\n", "light_surface = #ffffff\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("settings file lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "bad") || strings.Contains(string(b), "light_warn") {
		t.Errorf("a fallback or default value was stored:\n%s", b)
	}

	// Saving the other settings keeps the colours.
	saveRole(t, f, "both", nil)
	if read().Colours.Dark["background"] != "#000000" {
		t.Fatal("saving settings dropped the colours")
	}

	// Unknown modes or slots are refused; nothing changes.
	callUI(t, f, f.token, "/api/colours", map[string]any{"dark": map[string]string{"page": "#000000"}}, 400)
	callUI(t, f, f.token, "/api/colours", map[string]any{"system": map[string]string{}}, 400)

	// A file edited by hand with a bad value still loads; that slot shows the default.
	b = []byte(strings.Replace(string(b), "dark_text = #ffffff", "dark_text = #fff", 1))
	if err := os.WriteFile(ini, b, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(ini)
	if err != nil {
		t.Fatal(err)
	}
	if v := colourView(loaded.Colours); v.Dark["text"] != "#9f9e99" || v.Dark["background"] != "#000000" {
		t.Fatalf("hand-edited file %+v", v)
	}

	// Reset: all defaults store nothing.
	callUI(t, f, f.token, "/api/colours", map[string]any{"dark": config.DefaultColours[:8], "light": map[string]string{}}, 400) // an array is not a mode
	callUI(t, f, f.token, "/api/colours", map[string]any{"dark": map[string]string{}, "light": map[string]string{}}, 200)
	b, _ = os.ReadFile(ini)
	if strings.Contains(string(b), "#000000") {
		t.Fatalf("reset kept a colour:\n%s", b)
	}
}
