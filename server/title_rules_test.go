package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const rulesExample = `{
  "version": 1,
  "defaults": { "max_player_rooms": 4 },
  "titles": {
    "NPWR00001_00": {
      "note": "busy lobby game, keep it small",
      "max_rooms": 200,
      "max_room_size": 8,
      "max_player_rooms": 2,
      "max_players": 400
    },
    "NPWR00002_00": {
      "note": "uses its own netcode",
      "peer": false
    },
    "NPWR00003_00": {
      "note": "relay is too costly for this one",
      "relay": false,
      "max_rooms": 50
    }
  }
}`

func writeRules(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "title-rules.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTitleRulesStrictParse(t *testing.T) {
	r, err := parseTitleRules([]byte(`{"version":1}`))
	if err != nil || len(r.titles) != 0 || r.hasDefaults {
		t.Fatalf("minimal file: %v %+v", err, r)
	}
	if r, err = parseTitleRules([]byte(` {"version":1,"titles":{},"defaults":{}} `)); err != nil || !r.hasDefaults {
		t.Fatalf("empty sections: %v", err)
	}
	for name, bad := range map[string]string{
		"empty":           ``,
		"not json":        `{"version":1`,
		"array":           `[]`,
		"no version":      `{"titles":{}}`,
		"version 2":       `{"version":2}`,
		"version string":  `{"version":"1"}`,
		"version float":   `{"version":1.0}`,
		"null defaults":   `{"version":1,"defaults":null}`,
		"titles array":    `{"version":1,"titles":[]}`,
		"title not obj":   `{"version":1,"titles":{"A":1}}`,
		"number as text":  `{"version":1,"titles":{"A":{"max_rooms":"5"}}}`,
		"switch as 1":     `{"version":1,"titles":{"A":{"peer":1}}}`,
		"note as number":  `{"version":1,"titles":{"A":{"note":5}}}`,
		"null switch":     `{"version":1,"titles":{"A":{"relay":null}}}`,
		"nested in rule":  `{"version":1,"titles":{"A":{"max_rooms":{"x":1}}}}`,
		"exponent number": `{"version":1,"titles":{"A":{"max_rooms":1e2}}}`,
	} {
		if _, err := parseTitleRules([]byte(bad)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestTitleRulesRejectsUnknownField(t *testing.T) {
	for name, bad := range map[string]string{
		"top level":        `{"version":1,"extra":1}`,
		"in defaults":      `{"version":1,"defaults":{"max_room":3}}`,
		"in a title":       `{"version":1,"titles":{"A":{"max_rooms":3,"colour":"red"}}}`,
		"titles in a rule": `{"version":1,"titles":{"A":{"titles":{}}}}`,
	} {
		_, err := parseTitleRules([]byte(bad))
		if err == nil || !strings.Contains(err.Error(), "unknown") {
			t.Errorf("%s: want an unknown-field error, got %v", name, err)
		}
	}
}

func TestTitleRulesRejectsDuplicateAndTrailing(t *testing.T) {
	for name, bad := range map[string]string{
		"duplicate top":   `{"version":1,"version":1}`,
		"duplicate title": `{"version":1,"titles":{"A":{},"A":{}}}`,
		"duplicate field": `{"version":1,"titles":{"A":{"max_rooms":1,"max_rooms":2}}}`,
		"duplicate dflt":  `{"version":1,"defaults":{},"defaults":{}}`,
		"second object":   `{"version":1}{"version":1}`,
		"trailing text":   `{"version":1} x`,
		"trailing number": `{"version":1} 1`,
	} {
		if _, err := parseTitleRules([]byte(bad)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestTitleRulesBounds(t *testing.T) {
	field := func(name, v string) string { return `{"version":1,"titles":{"A":{"` + name + `":` + v + `}}}` }
	for _, c := range []struct {
		name     string
		lo, hi   string
		over, ok string
	}{
		{"max_rooms", "1", "100000", "100001", "50"},
		{"max_room_size", "1", "255", "256", "8"},
		{"max_player_rooms", "1", "64", "65", "2"},
		{"max_players", "1", "100000", "100001", "400"},
	} {
		for _, v := range []string{c.lo, c.hi, c.ok} {
			if _, err := parseTitleRules([]byte(field(c.name, v))); err != nil {
				t.Errorf("%s %s: %v", c.name, v, err)
			}
		}
		for _, v := range []string{"0", "-1", c.over, "99999999999999999999"} {
			if _, err := parseTitleRules([]byte(field(c.name, v))); err == nil {
				t.Errorf("%s %s accepted", c.name, v)
			}
		}
	}
	if _, err := parseTitleRules([]byte(field("note", `"`+strings.Repeat("x", 80)+`"`))); err != nil {
		t.Errorf("note of 80 bytes: %v", err)
	}
	for _, v := range []string{`"` + strings.Repeat("x", 81) + `"`, `"line\nbreak"`, `"caf\u00e9"`} {
		if _, err := parseTitleRules([]byte(field("note", v))); err == nil {
			t.Errorf("note %s accepted", v)
		}
	}
	var b strings.Builder
	b.WriteString(`{"version":1,"titles":{`)
	for i := 0; i <= maxRuleTitles; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"T` + strings.Repeat("0", 3-len(itoa(i))) + itoa(i) + `":{}`)
	}
	b.WriteString("}}")
	if _, err := parseTitleRules([]byte(b.String())); err == nil {
		t.Error("257 titles accepted")
	}
	s := strings.Replace(b.String(), `,"T256":{}`, "", 1)
	if r, err := parseTitleRules([]byte(s)); err != nil || len(r.titles) != maxRuleTitles {
		t.Errorf("256 titles: %v", err)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestTitleRulesBadTitleID(t *testing.T) {
	for _, id := range []string{``, `NPWR00001_00X`, `has space`, `caf\u00e9`, `tab\t`} {
		if _, err := parseTitleRules([]byte(`{"version":1,"titles":{"` + id + `":{}}}`)); err == nil {
			t.Errorf("title %q accepted", id)
		}
	}
	if _, err := parseTitleRules([]byte(`{"version":1,"titles":{"NPWR00001_00":{},"a":{}}}`)); err != nil {
		t.Error(err)
	}
}

func TestTitleRulesFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	p := writeRules(t, rulesExample)
	if _, err := loadTitleRules(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTitleRules(p); err != nil {
		t.Fatalf("0400: %v", err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604} {
		os.Chmod(p, mode)
		if _, err := loadTitleRules(p); err == nil || !strings.Contains(err.Error(), p) {
			t.Errorf("mode %o: want an error naming the file, got %v", mode, err)
		}
	}
	if _, err := loadTitleRules(filepath.Dir(p)); err == nil {
		t.Error("a directory was accepted")
	}
	if _, err := loadTitleRules(p + ".missing"); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestTitleRulesSizeCap(t *testing.T) {
	pad := func(n int) string { return `{"version":1,"titles":{"A":{"note":"x"}}}` + strings.Repeat(" ", n) }
	base := len(pad(0))
	if _, err := loadTitleRules(writeRules(t, pad(maxRulesFile-base))); err != nil {
		t.Fatalf("exactly 64 KiB: %v", err)
	}
	if _, err := loadTitleRules(writeRules(t, pad(maxRulesFile-base+1))); err == nil {
		t.Fatal("64 KiB and one byte accepted")
	}
}

func TestTitleRulesWorkedExample(t *testing.T) {
	r, err := loadTitleRules(writeRules(t, rulesExample))
	if err != nil {
		t.Fatal(err)
	}
	if !r.hasDefaults || r.defaults.MaxPlayerRooms != 4 || r.defaults.MaxRooms != 0 {
		t.Errorf("defaults: %+v", r.defaults)
	}
	one := r.titles["NPWR00001_00"]
	if one.MaxRooms != 200 || one.MaxRoomSize != 8 || one.MaxPlayerRooms != 2 || one.MaxPlayers != 400 || one.Peer != nil || one.Relay != nil || one.Note == "" {
		t.Errorf("title 1: %+v", one)
	}
	two := r.titles["NPWR00002_00"]
	if two.Peer == nil || *two.Peer || two.Relay != nil || two.MaxRooms != 0 {
		t.Errorf("title 2: %+v", two)
	}
	three := r.titles["NPWR00003_00"]
	if three.Relay == nil || *three.Relay || three.Peer != nil || three.MaxRooms != 50 {
		t.Errorf("title 3: %+v", three)
	}
	if len(r.titles) != 3 {
		t.Errorf("%d titles", len(r.titles))
	}
}

// With no flag the server holds no rules and says nothing about them.
func TestTitleRulesMissingFlagChangesNothing(t *testing.T) {
	s := NewServer(10, false)
	if s.titleRules.Load() != nil {
		t.Fatal("rules without a flag")
	}
	if err := s.reloadTitleRules("anything"); err != nil {
		t.Fatalf("reload without rules: %v", err)
	}
	if s.titleRules.Load() != nil {
		t.Fatal("reload created rules")
	}
	_, log := startMain(t, nil)
	if strings.Contains(log, "title rules") {
		t.Fatalf("a log line without the flag:\n%s", log)
	}
}

func TestTitleRulesStartFailsOnBadFile(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server in a subprocess")
	}
	bad := writeRules(t, `{"version":1,"titles":{"A":{"secret_looking_value_77":1}}}`)
	for name, path := range map[string]string{"invalid": bad, "missing": bad + ".missing"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMainProcess$")
		cmd.Env = append(cleanEnv(), "RE_PSN_TEST_MAIN=1", "RE_PSN_ADDR=127.0.0.1:0", "RE_PSN_TEST_ARGS=-title-rules="+path)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "title rules file") || !strings.Contains(string(out), filepath.Base(path)) {
			t.Errorf("%s: want a refusal naming the file, got %v:\n%s", name, err, out)
		}
	}
	// The same through the environment, and a good file starts.
	good := writeRules(t, rulesExample)
	_, log := startMain(t, []string{"RE_PSN_TITLE_RULES=" + good})
	if !strings.Contains(log, "title rules") || !strings.Contains(log, "titles=3") {
		t.Fatalf("no start-up line:\n%s", log)
	}
}

func TestTitleRulesReloadKeepsOldOnError(t *testing.T) {
	p := writeRules(t, rulesExample)
	s := NewServer(10, false)
	r, err := loadTitleRules(p)
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	if err := os.WriteFile(p, []byte(`{"version":1,"titles":{"B":{"max_rooms":7}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.reloadTitleRules(p); err != nil {
		t.Fatal(err)
	}
	st := s.titleRules.Load()
	if st.reloadFailed || len(st.rules.titles) != 1 || st.rules.titles["B"].MaxRooms != 7 {
		t.Fatalf("good reload: %+v", st)
	}
	good := st.rules
	for _, bad := range []string{`{"version":1,"titles":{"B":{"bogus":1}}}`, `{"version":2}`, ``} {
		os.WriteFile(p, []byte(bad), 0o600)
		if err := s.reloadTitleRules(p); err == nil {
			t.Fatalf("%q reloaded", bad)
		}
		if st := s.titleRules.Load(); st.rules != good || !st.reloadFailed {
			t.Fatalf("after %q: %+v", bad, st)
		}
	}
	os.Remove(p) // deleting the file is an error, not "no rules"
	if err := s.reloadTitleRules(p); err == nil || s.titleRules.Load().rules != good {
		t.Fatalf("deleted file: %v", err)
	}
	os.WriteFile(p, []byte(`{"version":1}`), 0o600)
	if err := s.reloadTitleRules(p); err != nil || s.titleRules.Load().reloadFailed {
		t.Fatalf("recovery: %v", err)
	}
}

// A reload, good or bad, never closes a connection or removes a room.
func TestTitleRulesReloadDoesNotEvict(t *testing.T) {
	p := writeRules(t, `{"version":1,"titles":{"NPWR00001_00":{"max_rooms":1}}}`)
	s, addr := startServer(t)
	r, err := loadTitleRules(p)
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	a, b := dial(t, addr, "NPWR00001_00", "alice", 3658), dial(t, addr, "NPWR00001_00", "bob", 3659)
	roomOf(t, a)
	for _, body := range []string{`{"version":1,"titles":{"NPWR00001_00":{"max_rooms":1}}}`, `{"version":1}`, `bad`} {
		os.WriteFile(p, []byte(body), 0o600)
		s.reloadTitleRules(p)
		s.mu.Lock()
		rooms, clients := len(s.rooms), len(s.clients)
		s.mu.Unlock()
		if rooms != 1 || clients != 2 {
			t.Fatalf("after %q: %d rooms, %d clients", body, rooms, clients)
		}
	}
	heartbeat(t, b, nil) // the connection still answers
}

func statsOf(t *testing.T, s *Server) (string, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, httptest.NewRequest("GET", "/api/stats", nil))
	if w.Code != 200 {
		t.Fatalf("stats: %d", w.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return w.Body.String(), m
}

func TestStatusShowsTitleRules(t *testing.T) {
	s := NewServer(10, false)
	r, err := loadTitleRules(writeRules(t, rulesExample))
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	_, m := statsOf(t, s)
	lim := m["limits"].(map[string]any)
	if lim["title_rules_state"] != "loaded" {
		t.Fatalf("state: %v", lim["title_rules_state"])
	}
	rows := lim["title_rules"].([]any)
	if len(rows) != 4 {
		t.Fatalf("%d rows", len(rows))
	}
	d := rows[0].(map[string]any)
	if d["defaults"] != true || d["max_player_rooms"] != float64(4) || d["title"] != nil {
		t.Errorf("defaults row: %v", d)
	}
	one := rows[1].(map[string]any)
	if one["title"] != "NPWR00001_00" || one["max_rooms"] != float64(200) || one["max_room_size"] != float64(8) || one["peer"] != nil {
		t.Errorf("title 1 row: %v", one)
	}
	if two := rows[2].(map[string]any); two["peer"] != false || two["relay"] != nil {
		t.Errorf("title 2 row: %v", two)
	}
	s.titleRules.Store(&titleRulesState{rules: r, reloadFailed: true})
	if _, m = statsOf(t, s); m["limits"].(map[string]any)["title_rules_state"] != "reload_failed" || len(m["limits"].(map[string]any)["title_rules"].([]any)) != 4 {
		t.Errorf("after a failed reload: %v", m["limits"])
	}
}

func TestStatusOmitsNote(t *testing.T) {
	s := NewServer(10, false)
	r, err := loadTitleRules(writeRules(t, rulesExample))
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	body, _ := statsOf(t, s)
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for _, text := range []string{body, w.Body.String()} {
		for _, note := range []string{"busy lobby", "own netcode", "too costly", `"note"`} {
			if strings.Contains(text, note) {
				t.Errorf("%q is on the status page or in the stats", note)
			}
		}
	}
}

func TestStatsJSONTitleRulesOmittedWithoutFile(t *testing.T) {
	body, m := statsOf(t, NewServer(10, false))
	if strings.Contains(body, "title_rules") {
		t.Fatalf("title rules in stats without a file: %s", body)
	}
	if _, ok := m["limits"].(map[string]any)["max_rooms"]; !ok {
		t.Fatal("limits missing")
	}
}
