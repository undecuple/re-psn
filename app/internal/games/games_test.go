package games

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeGivesOneForm(t *testing.T) {
	got := Normalize(Entry{" Alice's game ", " Play.Example.ORG:036100 ", " HTTPS://Play.Example.ORG:443/status ", " Alice_1 ", " NPWR00860_00 ", "", nil, false, nil})
	want := Entry{"Alice's game", "play.example.org:36100", "https://play.example.org/status", "Alice_1", "NPWR00860_00", "", nil, false, nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Normalize = %+v, want %+v", got, want)
	}
	// Servers report title IDs in upper case, so a lowercase one is stored the same way and still matches their rooms.
	// Only ASCII letters change: a dotless i or long s must not turn into a valid I or S.
	for in, want := range map[string]string{"npwr00860_00": "NPWR00860_00", " Npwr-a_1 ": "NPWR-A_1", "npwr\u0131": "NPWR\u0131", "\u017fx": "\u017fX"} {
		if got := Normalize(Entry{TitleID: in}).TitleID; got != want {
			t.Errorf("Normalize title %q = %q, want %q", in, got, want)
		}
	}
	var l List
	if err := l.Add(Entry{Name: "Game", Server: "h:1", TitleID: "npwr00860_00"}); err != nil || l.Entries[0].TitleID != "NPWR00860_00" {
		t.Errorf("a lowercase title ID was not stored in upper case: %v %+v", err, l.Entries)
	}
	for _, in := range []string{"npwr\u0131", "\u017fx"} {
		if err := Validate(Normalize(Entry{Name: "a", Server: "h:1", TitleID: in})); err == nil {
			t.Errorf("title %q was accepted", in)
		}
	}
}

func TestAddRejectsBadEntries(t *testing.T) {
	bad := []Entry{
		{"", "h:1", "", "", "", "", nil, false, nil},
		{strings.Repeat("x", MaxNameRunes+1), "h:1", "", "", "", "", nil, false, nil},
		{"a\nb", "h:1", "", "", "", "", nil, false, nil},
		{"a", "no port", "", "", "", "", nil, false, nil},
		{"a", "h:1", "ftp://h/s", "", "", "", nil, false, nil},
		{"a", "h:1", "http://u:p@h/s", "", "", "", nil, false, nil},
		{"a", "h:1", "", "ab", "", "", nil, false, nil},
		{"a", "h:1", "", "has space", "", "", nil, false, nil},
		{"a", "h:1", "", strings.Repeat("n", 17), "", "", nil, false, nil},
		{"a", "a;touch x:1", "", "", "", "", nil, false, nil},
		{"a", "$(cmd):1", "", "", "", "", nil, false, nil},
		{"a", "host name:1", "", "", "", "", nil, false, nil},
		{"a", "h`id`:1", "", "", "", "", nil, false, nil},
		{"a\u202eb", "h:1", "", "", "", "", nil, false, nil},
		{"a\u2066b", "h:1", "", "", "", "", nil, false, nil},
		{"a", "h:1", "", "", "NPWR00860_000", "", nil, false, nil},
		{"a", "h:1", "", "", "NPWR 0860", "", nil, false, nil},
		{"a", "h:1", "", "", "NPWR\u202e0860", "", nil, false, nil},
		{"a", "h:1", "", "", "<b>x</b>", "", nil, false, nil},
		{"a", "h:1", "", "", "NPWRé0860", "", nil, false, nil},
	}
	for _, e := range bad {
		var l List
		if err := l.Add(e); err == nil {
			t.Errorf("Add(%+v) was accepted", e)
		}
	}
	var l List
	if err := l.Add(Entry{"Game", "h:1", "", "Player_1", "NPWR00860_00", "", nil, false, nil}); err != nil {
		t.Errorf("a good entry was refused: %v", err)
	}
}

func TestNamesAreUniqueAndListIsCapped(t *testing.T) {
	var l List
	if err := l.Add(Entry{Name: "One", Server: "h:1"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(Entry{Name: " One ", Server: "other:2"}); err == nil {
		t.Error("a second game with the same name was accepted")
	}
	for i := 1; len(l.Entries) < MaxEntries; i++ {
		if err := l.Add(Entry{Name: "g" + strings.Repeat("x", i), Server: "h:1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Add(Entry{Name: "one more", Server: "h:1"}); err == nil {
		t.Error("the list grew past its cap")
	}
}

func TestRemove(t *testing.T) {
	var l List
	l.Add(Entry{Name: "A", Server: "h:1"})
	l.Add(Entry{Name: "B", Server: "h:2"})
	if !l.Remove(" A ") || len(l.Entries) != 1 || l.Entries[0].Name != "B" {
		t.Errorf("Remove left %+v", l.Entries)
	}
	if l.Remove("A") {
		t.Error("removed a game that was gone")
	}
}

func TestServerKeyMatchesTheSavedServerKey(t *testing.T) {
	e := Normalize(Entry{Name: "A", Server: "H:1", StatusURL: "http://H:80/s"})
	if got, want := ServerKey(e), "h:1\nhttp://h/s"; got != want {
		t.Errorf("ServerKey = %q, want %q", got, want)
	}
}

func TestParseIsStrict(t *testing.T) {
	ok := `{"version":1,"games":[{"name":"A","server":"h:1","player_name":"Abc"}]}`
	if l, err := Parse(strings.NewReader(ok)); err != nil || len(l.Entries) != 1 {
		t.Fatalf("own format refused: %v", err)
	}
	for name, in := range map[string]string{
		"version":   `{"version":4,"games":[]}`,
		"unknown":   `{"version":1,"games":[],"x":1}`,
		"field":     `{"version":1,"games":[{"name":"A","server":"h:1","token":"t"}]}`,
		"trailing":  `{"version":1,"games":[]} {}`,
		"duplicate": `{"version":1,"games":[{"name":"A","server":"h:1"},{"name":"A","server":"h:2"}]}`,
		"invalid":   `{"version":1,"games":[{"name":"A","server":"nope"}]}`,
		"empty":     ``,
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	big := `{"version":1,"games":[],"pad":"` + strings.Repeat("x", MaxFileBytes) + `"}`
	if _, err := Parse(strings.NewReader(big)); err == nil {
		t.Error("an oversize file was accepted")
	}
}

func TestMarshalRoundTrips(t *testing.T) {
	var l List
	l.Add(Entry{Name: "A", Server: "h:1", StatusURL: "http://h/s", PlayerName: "Abc"})
	l.Add(Entry{Name: "B", Server: "h:2"})
	b, err := l.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(strings.NewReader(string(b)))
	if err != nil || len(back.Entries) != 2 || !reflect.DeepEqual(back.Entries, l.Entries) {
		t.Errorf("round trip changed the list: %v %+v", err, back)
	}
	var empty List
	if b, _ := empty.Marshal(); !strings.Contains(string(b), `"games": []`) {
		t.Errorf("an empty list is not written as []: %s", b)
	}
}

// A list is written as version 1 while no game has a title ID, so app builds that know only version 1 can still read it,
// and as version 2 while any game has one. Version 1 never carries the field.
func TestTitleIDFileVersion(t *testing.T) {
	l := List{Entries: []Entry{
		{Name: "A", Server: "h:1"},
		{Name: "B", Server: "h:2", PlayerName: "Abc"},
	}}
	for _, title := range []string{"", "NPWR00860_00", ""} {
		l.Entries[1].TitleID = title
		b, err := l.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		version := `"version": 1`
		if title != "" {
			version = `"version": 2`
		}
		if !strings.Contains(string(b), version) || strings.Contains(string(b), `"title_id"`) != (title != "") {
			t.Fatalf("title %q wrote %s", title, b)
		}
		back, err := Parse(strings.NewReader(string(b)))
		if err != nil || len(back.Entries) != 2 || !reflect.DeepEqual(back.Entries[1], l.Entries[1]) {
			t.Fatalf("title %q did not round trip: %v %+v", title, err, back)
		}
	}
	const file = `{"version":%d,"games":[{"name":"A","server":"h:1"%s}]}`
	for _, tc := range []struct {
		version int
		field   string
		valid   bool
		title   string
	}{
		{1, "", true, ""},
		{1, `,"title_id":"NPWR00860_00"`, false, ""},
		{1, `,"title_id":""`, false, ""},
		{1, `,"title_id":null`, false, ""},
		{2, "", true, ""},
		{2, `,"title_id":"NPWR00860_00"`, true, "NPWR00860_00"},
		{2, `,"title_id":"npwr00860_00"`, true, "NPWR00860_00"},
		{2, `,"title_id":""`, true, ""},
		{2, `,"title_id":null`, false, ""},
		{2, `,"title_id":12`, false, ""},
		{2, `,"title_id":"NPWR00860_000"`, false, ""},
		{2, `,"extra":true`, false, ""},
	} {
		input := fmt.Sprintf(file, tc.version, tc.field)
		back, err := Parse(strings.NewReader(input))
		if (err == nil) != tc.valid || tc.valid && (len(back.Entries) != 1 || back.Entries[0].TitleID != tc.title) {
			t.Errorf("Parse(%s) returned %+v, %v", input, back, err)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	path := filepath.Join(dir, FileName)
	if l, err := Load(path); err != nil || len(l.Entries) != 0 {
		t.Fatalf("a missing file is not an empty list: %v", err)
	}
	var l List
	l.Add(Entry{Name: "A", Server: "h:1"})
	if err := Save(path, &l); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
	if back, err := Load(path); err != nil || len(back.Entries) != 1 {
		t.Errorf("load after save: %v", err)
	}
}

func TestCorruptFileIsRefusedAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	os.WriteFile(path, []byte("not json"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("a corrupt file was read")
	}
	if b, _ := os.ReadFile(path); string(b) != "not json" {
		t.Error("the corrupt file was changed")
	}
}

func TestPathForIsBesideTheSettingsFile(t *testing.T) {
	if got := PathFor(filepath.Join("a", "re-psn.ini")); got != filepath.Join("a", FileName) {
		t.Errorf("PathFor = %q", got)
	}
}

func TestPlainServer(t *testing.T) {
	for _, s := range []string{"play.example.org:36100", "10.0.0.2:1", "[::1]:36100", "my_host-1.lan:2"} {
		if !PlainServer(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "a b:1", "a;b:1", "$(x):1", "a`b`:1", "a'b:1", "a\"b:1", "a|b:1", "a&b:1", "a\nb:1", "a>b:1", "a\\b:1"} {
		if PlainServer(s) {
			t.Errorf("%q accepted", s)
		}
	}
}
