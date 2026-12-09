package games

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func lastList(t *testing.T) *List {
	t.Helper()
	var l List
	for _, e := range []Entry{
		{Name: "Racer RPCS3", Server: "h:1", TitleID: "NPWR00860_00", Program: testProgram()},
		{Name: "Racer port", Server: "h:1", TitleID: "NPWR00860_00", Program: testProgram()},
		{Name: "No program", Server: "h:1", TitleID: "NPWR00860_00"},
		{Name: "Other", Server: "h:1", TitleID: "NPWR11111_00", Program: testProgram()},
	} {
		if err := l.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return &l
}

func TestLastUsedRecordAndFor(t *testing.T) {
	l := lastList(t)
	u := LastUsed{}.Record(l, "NPWR00860_00", "Racer port")
	if got := u.For(l, "NPWR00860_00"); got != "Racer port" {
		t.Fatalf("For = %q", got)
	}
	u = u.Record(l, "NPWR11111_00", "Other").Record(l, "NPWR00860_00", "Racer RPCS3")
	if len(u) != 2 || u["NPWR00860_00"] != "Racer RPCS3" || u["NPWR11111_00"] != "Other" {
		t.Fatalf("records %v", u)
	}
	// A game without a program, a game with another title, or no game at all is never recorded.
	for _, bad := range [][2]string{{"NPWR00860_00", "No program"}, {"NPWR00860_00", "Other"}, {"NPWR00860_00", "Missing"}} {
		if got := u.Record(l, bad[0], bad[1]); got["NPWR00860_00"] != "Racer RPCS3" {
			t.Errorf("recorded %v: %v", bad, got)
		}
	}
}

// A record for a game that was removed, renamed, given another title or no program no longer counts, and the next
// Record drops it.
func TestLastUsedStaleRecordFallsBack(t *testing.T) {
	l := lastList(t)
	u := LastUsed{"NPWR00860_00": "Racer port", "NPWR11111_00": "Other"}
	l.Remove("Racer port")
	if got := u.For(l, "NPWR00860_00"); got != "" {
		t.Fatalf("a removed game is still last used: %q", got)
	}
	other := l.Entries[l.Index("Other")]
	other.Name = "Renamed"
	if err := l.Replace("Other", other); err != nil {
		t.Fatal(err)
	}
	if got := u.For(l, "NPWR11111_00"); got != "" {
		t.Fatalf("a renamed game is still last used: %q", got)
	}
	if cur := u.Current(l); len(cur) != 0 {
		t.Fatalf("current records %v", cur)
	}
	if next := u.Record(l, "NPWR00860_00", "Racer RPCS3"); len(next) != 1 || next["NPWR00860_00"] != "Racer RPCS3" {
		t.Fatalf("stale records kept: %v", next)
	}
	rpcs3 := l.Entries[l.Index("Racer RPCS3")]
	rpcs3.Program = ""
	if err := l.Replace("Racer RPCS3", rpcs3); err != nil {
		t.Fatal(err)
	}
	if got := (LastUsed{"NPWR00860_00": "Racer RPCS3"}).For(l, "NPWR00860_00"); got != "" {
		t.Fatalf("a game without a program is still last used: %q", got)
	}
}

func TestLastUsedSaveLoad(t *testing.T) {
	path := LastPathFor(filepath.Join(t.TempDir(), "sub", "re-psn.ini"))
	if filepath.Base(path) != LastFileName {
		t.Fatalf("path %s", path)
	}
	if u, err := LoadLastUsed(path); err != nil || len(u) != 0 {
		t.Fatalf("a missing file: %v %v", u, err)
	}
	if err := SaveLastUsed(path, LastUsed{"NPWR00860_00": "Racer <port> & co"}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
	u, err := LoadLastUsed(path)
	if err != nil || u["NPWR00860_00"] != "Racer <port> & co" || len(u) != 1 {
		t.Fatalf("load after save: %v %v", u, err)
	}
}

func TestParseLastUsedIsStrict(t *testing.T) {
	long := strings.Repeat("x", MaxNameRunes+1)
	for _, bad := range []string{
		"", "not json", `{"version":2,"last_used":{}}`, `{"version":1,"last_used":{},"x":1}`,
		`{"version":1,"last_used":{}} {}`, `{"version":1,"last_used":{"npwr00860_00":"A"}}`,
		`{"version":1,"last_used":{"NPWR00860_000":"A"}}`, `{"version":1,"last_used":{"NPWR00860_00":""}}`,
		`{"version":1,"last_used":{"NPWR00860_00":"` + long + `"}}`, `{"version":1,"last_used":{"NPWR00860_00":"a\u0007"}}`,
		`{"version":1,"last_used":{"NPWR00860_00":"a‮"}}`, `{"version":1,"last_used":{"NPWR00860_00":1}}`,
	} {
		if _, err := ParseLastUsed(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if u, err := ParseLastUsed(strings.NewReader(`{"version":1,"last_used":{"NPWR00860_00":"Gone"}}`)); err != nil || u["NPWR00860_00"] != "Gone" {
		t.Errorf("a record for a game no longer listed must still parse: %v %v", u, err)
	}
	var many strings.Builder
	many.WriteString(`{"version":1,"last_used":{`)
	for i := 0; i <= MaxEntries; i++ {
		if i > 0 {
			many.WriteString(",")
		}
		many.WriteString(fmt.Sprintf(`"T%03d":"G"`, i))
	}
	many.WriteString("}}")
	if _, err := ParseLastUsed(strings.NewReader(many.String())); err == nil {
		t.Error("accepted more titles than games")
	}
	big := `{"version":1,"last_used":{"A":"` + strings.Repeat(" ", maxLastBytes) + `x"}}`
	if _, err := ParseLastUsed(strings.NewReader(big)); err == nil {
		t.Error("accepted an oversized file")
	}
}
