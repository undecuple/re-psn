package config

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidColour(t *testing.T) {
	for _, v := range []string{"#000000", "#a7d8b0", "#A7D8B0", "#FfFfFf"} {
		if !ValidColour(v) {
			t.Errorf("%q refused", v)
		}
	}
	for _, v := range []string{"", "#fff", "a7d8b0", "#a7d8b00", "#a7d8bg", "#a7d8b", " #a7d8b0", "#a7d8b0 ", "rgb(1,2,3)", "red", "#ａ7d8b0", "#a7d8b\x00"} {
		if ValidColour(v) {
			t.Errorf("%q accepted", v)
		}
	}
}

func TestColourIndexAndKeys(t *testing.T) {
	if i := ColourIndex(ThemeDark, "background"); i != 0 {
		t.Fatalf("dark background at %d", i)
	}
	if i := ColourIndex(ThemeLight, "bad"); i != len(Colours{})-1 {
		t.Fatalf("light bad at %d", i)
	}
	if ColourIndex(ThemeSystem, "text") != -1 || ColourIndex(ThemeDark, "page") != -1 {
		t.Fatal("unknown mode or slot has an index")
	}
	if colourKey(0) != "dark_background" || colourKey(len(Colours{})-1) != "light_bad" {
		t.Fatalf("keys %q %q", colourKey(0), colourKey(len(Colours{})-1))
	}
}

func TestColoursFallBackToDefaults(t *testing.T) {
	var c Colours
	c[ColourIndex(ThemeDark, "text")] = "#ABCDEF"    // valid: kept, lower case
	c[ColourIndex(ThemeDark, "muted")] = "#12345"    // too short: default
	c[ColourIndex(ThemeLight, "accent")] = "blue"    // not hex: default
	c[ColourIndex(ThemeLight, "bad")] = "#4f3829"    // the default itself
	c[ColourIndex(ThemeLight, "good")] = "#00ff00ff" // too long: default
	r := c.Resolved()
	for i := range r {
		want := DefaultColours[i]
		if i == ColourIndex(ThemeDark, "text") {
			want = "#abcdef"
		}
		if r[i] != want {
			t.Errorf("%s = %q, want %q", colourKey(i), r[i], want)
		}
	}
	st := c.Stored()
	for i, v := range st {
		if (i == ColourIndex(ThemeDark, "text")) != (v != "") {
			t.Errorf("stored %s = %q", colourKey(i), v)
		}
	}
	if (Colours{}).Stored() != (Colours{}) || DefaultColours.Stored() != (Colours{}) {
		t.Fatal("defaults are stored")
	}
}

// The same sums as contrast() in app.js and status.js; tools/client_ui.test.js checks the JavaScript against these values.
func TestContrast(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"#000000", "#ffffff", 21},
		{"#ffffff", "#000000", 21},
		{"#777777", "#777777", 1},
		{"#777777", "#ffffff", 4.478},
		{"#767676", "#ffffff", 4.542},
		{"#7a837c", "#161719", 4.583},
	}
	for _, c := range cases {
		if got := Contrast(c.a, c.b); math.Abs(got-c.want) > 0.001 {
			t.Errorf("Contrast(%s, %s) = %.4f, want %.3f", c.a, c.b, got, c.want)
		}
	}
}

func TestDefaultColoursPassContrast(t *testing.T) {
	for _, mode := range ColourModes {
		if low := DefaultColours.LowContrast(mode); len(low) != 0 {
			t.Errorf("%s defaults below %.1f:1: %v", mode, MinContrast, low)
		}
	}
	var c Colours
	c[ColourIndex(ThemeDark, "muted")] = "#333333"
	got := strings.Join(c.LowContrast(ThemeDark), ", ")
	if got != "muted on background, muted on surface" {
		t.Fatalf("low contrast %q", got)
	}
	if len(c.LowContrast(ThemeLight)) != 0 {
		t.Fatal("a dark slot warns in light mode")
	}
}

func TestColoursInFile(t *testing.T) {
	// A bad colour never fails the file; it is kept as written and resolves to the default.
	text := sample + "\n[colours]\n# mine\ndark_background = #000000\ndark_text = not-a-colour\nlight_text=#ABCDEF\nother = kept\n"
	f, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if f.Colours[ColourIndex(ThemeDark, "text")] != "not-a-colour" {
		t.Fatalf("bad value not kept as written: %q", f.Colours[ColourIndex(ThemeDark, "text")])
	}
	r := f.Colours.Resolved()
	if r[ColourIndex(ThemeDark, "background")] != "#000000" || r[ColourIndex(ThemeDark, "text")] != DefaultColours[ColourIndex(ThemeDark, "text")] || r[ColourIndex(ThemeLight, "text")] != "#abcdef" {
		t.Fatalf("resolved %v", r)
	}
	if _, err := Parse(strings.NewReader("[colours]\ndark_bad = #000000\ndark_bad = #111111\n")); err == nil {
		t.Fatal("a colour set twice was accepted")
	}

	// Save and load: the stored set round-trips, other lines in [colours] stay, unset slots are written empty.
	path := filepath.Join(t.TempDir(), "re-psn", FileName)
	f.Colours = f.Colours.Stored()
	f.Colours[ColourIndex(ThemeLight, "warn")] = "#123456"
	if err := Save(path, f); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Settings != f.Settings {
		t.Fatalf("loaded %+v, saved %+v", got.Colours, f.Colours)
	}
	b, _ := got.Bytes()
	for _, want := range []string{"# mine\n", "other = kept\n", "dark_text =\n", "light_text = #abcdef\n", "light_warn = #123456\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("file lacks %q:\n%s", want, b)
		}
	}

	// A file without [colours] gains the section only when a colour is set.
	empty := &File{Settings: Settings{Mode: ModePlay}}
	b, _ = empty.Bytes()
	if strings.Contains(string(b), "[colours]") {
		t.Fatalf("empty colours written:\n%s", b)
	}
	empty.Colours[ColourIndex(ThemeDark, "accent")] = "#00ff00"
	b, _ = empty.Bytes()
	if !strings.Contains(string(b), "[colours]\ndark_accent = #00ff00\n") {
		t.Fatalf("colours section missing:\n%s", b)
	}
}
