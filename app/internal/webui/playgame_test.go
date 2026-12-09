package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/addlink"
	"github.com/undecuple/re-psn/app/internal/games"
	"github.com/undecuple/re-psn/app/internal/launch"
)

// starts records what Play would have started, instead of starting it.
type starts struct {
	mu   sync.Mutex
	runs []launch.Command
}

func (s *starts) start(c launch.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, c)
	return nil
}

func (s *starts) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runs)
}

func (s *starts) last() launch.Command {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[len(s.runs)-1]
}

// makeProgram writes a program file the app accepts on this system.
func makeProgram(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// launchKey is the launch key the state shows for a saved game, as the page would send it back.
func launchKey(t *testing.T, f fixture, name string) string {
	t.Helper()
	for _, g := range gameState(t, f).Entries {
		if g.Name == name {
			return g.LaunchKey
		}
	}
	return ""
}

// playFixture is a Play-mode app with one saved server and a recorder in place of starting programs.
func playFixture(t *testing.T) (fixture, *starts) {
	t.Helper()
	f := serveUI(t)
	rec := &starts{}
	f.server.start = rec.start
	saveRole(t, f, "play", nil)
	addServer(t, f, "Friends", "play.example.org:36100", "", 200)
	return f, rec
}

func gameBody(name, program string, args []string) map[string]any {
	return map[string]any{"name": name, "server": "play.example.org:36100", "status_url": "", "player_name": "", "title_id": "NPWR00860_00", "program": program, "args": args}
}

type playAnswer struct {
	Confirm string   `json:"confirm"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
	Shared  bool     `json:"allow_shared"`
	Games   *struct {
		Entries []GameRow `json:"entries"`
	} `json:"games"`
}

func pressPlay(t *testing.T, f fixture, body map[string]any, want int) playAnswer {
	t.Helper()
	var a playAnswer
	b := callUI(t, f, f.token, "/api/games/play", body, want)
	if want == 200 {
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func rowPlay(t *testing.T, f fixture, name, program string) map[string]any {
	t.Helper()
	return map[string]any{"name": name, "program": program, "launch_key": launchKey(t, f, name), "server": "play.example.org:36100", "title": "NPWR00860_00", "room": "", "link": false, "confirm": ""}
}

func TestGameProgramIsCheckedBeforeSaving(t *testing.T) {
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	for name, program := range map[string]string{
		"relative":  "game",
		"missing":   filepath.Join(filepath.Dir(prog), "missing"),
		"directory": filepath.Dir(prog),
	} {
		if b := callUI(t, f, f.token, "/api/games/add", gameBody("G", program, nil), 400); !strings.Contains(string(b), "error") {
			t.Errorf("%s: %s", name, b)
		}
	}
	if runtime.GOOS == "windows" {
		bat := filepath.Join(filepath.Dir(prog), "game.bat")
		os.WriteFile(bat, []byte("@echo off\n"), 0o644)
		callUI(t, f, f.token, "/api/games/add", gameBody("G", bat, nil), 400)
	} else {
		plain := filepath.Join(filepath.Dir(prog), "plain")
		os.WriteFile(plain, []byte("x"), 0o644)
		if b := callUI(t, f, f.token, "/api/games/add", gameBody("G", plain, nil), 400); !strings.Contains(string(b), "chmod +x") {
			t.Errorf("a file without the executable bit: %s", b)
		}
	}
	callUI(t, f, f.token, "/api/games/add", gameBody("G", "", []string{"-x"}), 400)
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, []string{""}), 400)
	// A request can never carry a confirmation in.
	forged := gameBody("G", prog, nil)
	forged["program_confirmed"] = map[string]any{"path": prog, "size": 10, "mtime_ns": 1}
	callUI(t, f, f.token, "/api/games/add", forged, 400)
	if l := gameState(t, f); len(l.Entries) != 0 {
		t.Fatalf("a refused game was saved: %+v", l.Entries)
	}

	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, []string{"--fullscreen", "a b"}), 200)
	l := gameState(t, f)
	if len(l.Entries) != 1 || l.Entries[0].Program != prog || strings.Join(l.Entries[0].Args, "|") != "--fullscreen|a b" || l.Entries[0].Confirmed != nil {
		t.Fatalf("saved %+v", l.Entries)
	}
	// Edit replaces the game in place; editing onto a missing one or another game's name is refused.
	edit := gameBody("G2", prog, nil)
	edit["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", edit, 200)
	if l = gameState(t, f); len(l.Entries) != 1 || l.Entries[0].Name != "G2" || l.Entries[0].Args != nil {
		t.Fatalf("edited %+v", l.Entries)
	}
	edit["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", edit, 400)
	if rec.count() != 0 {
		t.Fatal("saving a game started something")
	}
}

func TestGamePlayConfirmsOnceAndStartsWithCheckedEnvironment(t *testing.T) {
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, []string{"a b", "$(id)"}), 200)
	t.Setenv("PSNR_ROOM", "666")
	t.Setenv("PSNR_SERVER", "evil.example.org:1")

	// The first Play asks to confirm the full path and starts nothing; a wrong or missing token asks again.
	a := pressPlay(t, f, rowPlay(t, f, "G", prog), 200)
	if a.Confirm == "" || a.Program != prog || a.Games != nil || rec.count() != 0 {
		t.Fatalf("first Play: %+v, %d starts", a, rec.count())
	}
	wrong := rowPlay(t, f, "G", prog)
	wrong["confirm"] = "1-2"
	if again := pressPlay(t, f, wrong, 200); again.Confirm != a.Confirm || rec.count() != 0 {
		t.Fatalf("a wrong confirmation started the game: %+v", again)
	}
	ok := rowPlay(t, f, "G", prog)
	ok["confirm"] = a.Confirm
	if got := pressPlay(t, f, ok, 200); got.Confirm != "" || got.Games == nil || rec.count() != 1 {
		t.Fatalf("confirmed Play: %+v, %d starts", got, rec.count())
	}
	run := rec.last()
	if run.Program != prog || strings.Join(run.Args, "|") != "a b|$(id)" {
		t.Fatalf("started %+v", run)
	}
	var psnr []string
	for _, kv := range run.Env {
		if strings.HasPrefix(strings.ToUpper(kv), "PSNR_") {
			psnr = append(psnr, kv)
		}
	}
	if strings.Join(psnr, " ") != "PSNR_SERVER=play.example.org:36100 PSNR_TITLE=NPWR00860_00" {
		t.Fatalf("PSNR_ environment %q", psnr)
	}
	// Remembered: the next Play starts at once, and the answer is kept in games.json.
	if got := pressPlay(t, f, rowPlay(t, f, "G", prog), 200); got.Confirm != "" || rec.count() != 2 {
		t.Fatalf("second Play asked again: %+v", got)
	}
	if l, err := games.Load(games.PathFor(f.server.opts.ConfigPath)); err != nil || l.Entries[0].Confirmed == nil {
		t.Fatalf("confirmation not saved: %v %+v", err, l)
	}
	// A changed file (size or modification time) asks again.
	os.WriteFile(prog, []byte("#!/bin/sh\n# updated\n"), 0o755)
	if got := pressPlay(t, f, rowPlay(t, f, "G", prog), 200); got.Confirm == "" || rec.count() != 2 {
		t.Fatalf("a changed program was not confirmed again: %+v", got)
	}
	ok["confirm"] = pressPlay(t, f, rowPlay(t, f, "G", prog), 200).Confirm
	pressPlay(t, f, ok, 200)
	later := time.Now().Add(time.Hour)
	os.Chtimes(prog, later, later)
	if got := pressPlay(t, f, rowPlay(t, f, "G", prog), 200); got.Confirm == "" {
		t.Fatal("a program with a new modification time was not confirmed again")
	}
	// A new path asks again too.
	other := makeProgram(t, "other")
	edit := gameBody("G", other, nil)
	edit["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", edit, 200)
	if got := pressPlay(t, f, rowPlay(t, f, "G", other), 200); got.Confirm == "" || got.Program != other {
		t.Fatalf("a new program was not confirmed: %+v", got)
	}
}

func TestGamePlayRefusesWhatThePageDidNotShow(t *testing.T) {
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 200)
	callUI(t, f, f.token, "/api/games/add", map[string]any{"name": "NoProgram", "server": "play.example.org:36100", "title_id": "NPWR00860_00"}, 200)
	for name, change := range map[string]func(map[string]any){
		"other program": func(q map[string]any) { q["program"] = prog + "x" },
		"other key":     func(q map[string]any) { q["launch_key"] = "0123" },
		"no key":        func(q map[string]any) { delete(q, "launch_key") },
		"other server":  func(q map[string]any) { q["server"] = "other.example.org:36100" },
		"other title":   func(q map[string]any) { q["title"] = "NPWR00000_00" },
		"a room":        func(q map[string]any) { q["room"] = "7" },
		"unknown game":  func(q map[string]any) { q["name"] = "Missing" },
		"no program":    func(q map[string]any) { q["name"] = "NoProgram"; q["program"] = "" },
		"a link":        func(q map[string]any) { q["link"] = true },
		"extra field":   func(q map[string]any) { q["args"] = []string{"-x"} },
	} {
		q := rowPlay(t, f, "G", prog)
		change(q)
		pressPlay(t, f, q, 400)
		if rec.count() != 0 {
			t.Fatalf("%s: started", name)
		}
	}
	// A title the game cannot be given is refused with the reason, and nothing starts.
	callUI(t, f, f.token, "/api/games/add", map[string]any{"name": "Odd", "server": "play.example.org:36100", "title_id": "SYNTH", "program": prog}, 200)
	q := rowPlay(t, f, "Odd", prog)
	q["title"] = "SYNTH"
	if b := callUI(t, f, f.token, "/api/games/play", q, 400); !strings.Contains(string(b), "title ID") || rec.count() != 0 {
		t.Fatalf("an odd title: %s", b)
	}
	// Host-only mode has no Play.
	saveRole(t, f, "host", nil)
	pressPlay(t, f, rowPlay(t, f, "G", prog), 403)
}

// Play from a join link uses the link's server, title and room, only while they match the link a page was last given,
// and only once the player saved that server.
func TestGamePlayFromALinkMatchesTheCurrentPreselection(t *testing.T) {
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 200)
	confirmed := rowPlay(t, f, "G", prog)
	confirmed["confirm"] = pressPlay(t, f, rowPlay(t, f, "G", prog), 200).Confirm
	pressPlay(t, f, confirmed, 200)
	starts := rec.count()

	linkPlay := func(server, room string) map[string]any {
		return map[string]any{"name": "G", "program": prog, "launch_key": launchKey(t, f, "G"), "server": server, "title": "NPWR00860_00", "room": room, "link": true, "confirm": ""}
	}
	// No link has reached a page yet.
	pressPlay(t, f, linkPlay("friend.example.org:36101", "42"), 400)

	offer := func(raw string) {
		t.Helper()
		j, err := addlink.ParseJoin(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.server.OfferJoin(j); err != nil {
			t.Fatal(err)
		}
		f.server.mu.Lock()
		f.server.bootstrap, f.server.bootstrapExpires = f.nonce, time.Now().Add(time.Minute)
		f.server.mu.Unlock()
		openJoinReply(t, f, f.nonce)
	}
	offer("re-psn://join?server=friend.example.org:36101&title=NPWR00860_00&room=42")
	// The link's server is not saved yet: refused, with the reason.
	if b := callUI(t, f, f.token, "/api/games/play", linkPlay("friend.example.org:36101", "42"), 400); !strings.Contains(string(b), "saved servers") {
		t.Fatalf("an unsaved link server: %s", b)
	}
	addServer(t, f, "Friend", "friend.example.org:36101", "", 200)
	pressPlay(t, f, linkPlay("friend.example.org:36101", "41"), 400) // not the room shown
	pressPlay(t, f, linkPlay("play.example.org:36100", "42"), 400)   // not the link's server
	if got := pressPlay(t, f, linkPlay("friend.example.org:36101", "42"), 200); got.Confirm != "" || rec.count() != starts+1 {
		t.Fatalf("link Play: %+v", got)
	}
	var psnr []string
	for _, kv := range rec.last().Env {
		if strings.HasPrefix(kv, "PSNR_") {
			psnr = append(psnr, kv)
		}
	}
	if strings.Join(psnr, " ") != "PSNR_SERVER=friend.example.org:36101 PSNR_TITLE=NPWR00860_00 PSNR_ROOM=42" {
		t.Fatalf("link environment %q", psnr)
	}
	// A second link arrives: the first one's values are refused from then on.
	offer("re-psn://join?server=friend.example.org:36101&title=NPWR00860_00&room=43")
	if b := callUI(t, f, f.token, "/api/games/play", linkPlay("friend.example.org:36101", "42"), 400); !strings.Contains(string(b), "open the newest join link") {
		t.Fatalf("a superseded link: %s", b)
	}
	pressPlay(t, f, linkPlay("friend.example.org:36101", "43"), 200)
	// A room the game cannot be given (above 4294967295) is refused with the reason.
	offer("re-psn://join?server=friend.example.org:36101&title=NPWR00860_00&room=4294967296")
	if b := callUI(t, f, f.token, "/api/games/play", linkPlay("friend.example.org:36101", "4294967296"), 400); !strings.Contains(string(b), "room") {
		t.Fatalf("a large room: %s", b)
	}
	// A link for another title cannot start this game.
	offer("re-psn://join?server=friend.example.org:36101&title=NPWR11111_00&room=5")
	q := linkPlay("friend.example.org:36101", "5")
	q["title"] = "NPWR11111_00"
	pressPlay(t, f, q, 400)
	if rec.count() != starts+2 {
		t.Fatalf("%d starts, want %d", rec.count(), starts+2)
	}
}

// A re-psn:// link has no way to name a program or arguments, and handing one to a page starts and saves nothing.
func TestLinksCannotSetAProgramOrStartAnything(t *testing.T) {
	for _, raw := range []string{
		"re-psn://join?server=h.example:1&title=NPWR00860_00&room=1&program=/bin/sh",
		"re-psn://join?server=h.example:1&title=NPWR00860_00&room=1&args=-c",
		"re-psn://join?server=h.example:1&title=NPWR00860_00&room=1&env=PSNR_ROOM%3D1",
		"re-psn://add?server=h.example&program=/bin/sh",
		"re-psn://add?server=h.example&args=x",
		"re-psn://join?server=h.example:1&title=NPWR00860_00&room=1&allow_shared=1",
		"re-psn://add?server=h.example&allow_shared=true",
	} {
		_, joinErr := addlink.ParseJoin(raw)
		_, addErr := addlink.Parse(raw)
		if joinErr == nil || addErr == nil {
			t.Errorf("a link naming a program was accepted: %s", raw)
		}
	}
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 200)
	before, _ := os.ReadFile(games.PathFor(f.server.opts.ConfigPath))
	j, _ := addlink.ParseJoin("re-psn://join?server=play.example.org:36100&title=NPWR00860_00&room=1")
	if err := f.server.OfferJoin(j); err != nil {
		t.Fatal(err)
	}
	f.server.mu.Lock()
	f.server.bootstrap, f.server.bootstrapExpires = f.nonce, time.Now().Add(time.Minute)
	f.server.mu.Unlock()
	raw := callUI(t, f, f.nonce, "/api/open", struct{}{}, 200)
	if strings.Contains(string(raw), "program") || strings.Contains(string(raw), "args") || strings.Contains(string(raw), "allow_shared") {
		t.Fatalf("the launch exchange carries more than the link: %s", raw)
	}
	after, _ := os.ReadFile(games.PathFor(f.server.opts.ConfigPath))
	if string(before) != string(after) || rec.count() != 0 {
		t.Fatalf("a link changed games.json or started something (%d starts)", rec.count())
	}
}

// An edit in another tab changes what Play would start: a page that still shows the old arguments is refused, and the
// new arguments need a new confirmation, which shows them.
func TestGamePlayRefusesAfterAnEditElsewhere(t *testing.T) {
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, []string{"--safe"}), 200)
	shown := rowPlay(t, f, "G", prog)
	first := pressPlay(t, f, shown, 200)
	if strings.Join(first.Args, "|") != "--safe" {
		t.Fatalf("the confirmation does not show the arguments: %+v", first)
	}
	shown["confirm"] = first.Confirm
	pressPlay(t, f, shown, 200)
	shown["confirm"] = ""
	if pressPlay(t, f, shown, 200); rec.count() != 2 {
		t.Fatal("a confirmed program asked again")
	}
	// Only the arguments change: the old page is refused, and the confirmation no longer counts.
	edit := gameBody("G", prog, []string{"--other", "a b"})
	edit["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", edit, 200)
	if l, _ := games.Load(games.PathFor(f.server.opts.ConfigPath)); l.Entries[0].Confirmed != nil {
		t.Fatalf("changing only the arguments kept the confirmation: %+v", l.Entries[0])
	}
	if b := callUI(t, f, f.token, "/api/games/play", shown, 400); !strings.Contains(string(b), "arguments") || rec.count() != 2 {
		t.Fatalf("Play with the old arguments shown: %s, %d starts", b, rec.count())
	}
	fresh := rowPlay(t, f, "G", prog)
	again := pressPlay(t, f, fresh, 200)
	if again.Confirm == "" || again.Confirm == first.Confirm || strings.Join(again.Args, "|") != "--other|a b" || rec.count() != 2 {
		t.Fatalf("new arguments were not confirmed again: %+v", again)
	}
	fresh["confirm"] = first.Confirm
	if got := pressPlay(t, f, fresh, 200); got.Confirm == "" || rec.count() != 2 {
		t.Fatal("the old arguments' confirmation started the new ones")
	}
	fresh["confirm"] = again.Confirm
	if pressPlay(t, f, fresh, 200); rec.count() != 3 || strings.Join(rec.last().Args, "|") != "--other|a b" {
		t.Fatalf("Play with the new arguments: %d starts", rec.count())
	}
}

// A program saved through a link is saved, confirmed and started at the file the link leads to; if the saved path later
// becomes a link, Play refuses.
func TestGameProgramLinksAreResolved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows")
	}
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	link := filepath.Join(filepath.Dir(prog), "game-link")
	if err := os.Symlink(prog, link); err != nil {
		t.Fatal(err)
	}
	callUI(t, f, f.token, "/api/games/add", gameBody("G", link, nil), 200)
	if l := gameState(t, f); l.Entries[0].Program != prog {
		t.Fatalf("saved %q, want the resolved %q", l.Entries[0].Program, prog)
	}
	a := pressPlay(t, f, rowPlay(t, f, "G", prog), 200)
	if a.Program != prog {
		t.Fatalf("the confirmation shows %q, want %q", a.Program, prog)
	}
	q := rowPlay(t, f, "G", prog)
	q["confirm"] = a.Confirm
	if pressPlay(t, f, q, 200); rec.count() != 1 || rec.last().Program != prog {
		t.Fatalf("started %+v", rec.runs)
	}
	// The saved path is now a link to another program: refused, with where it leads.
	other := makeProgram(t, "other")
	os.Remove(prog)
	if err := os.Symlink(other, prog); err != nil {
		t.Fatal(err)
	}
	if b := callUI(t, f, f.token, "/api/games/play", rowPlay(t, f, "G", prog), 400); !strings.Contains(string(b), "now leads to "+other) || rec.count() != 1 {
		t.Fatalf("a saved path that became a link: %s", b)
	}
}

// On Unix a program others may write to, or in a folder others may write to, is refused at save and at Play.
func TestGameProgramMustNotBeWritableByOthers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 200)
	q := rowPlay(t, f, "G", prog)
	q["confirm"] = pressPlay(t, f, q, 200).Confirm
	pressPlay(t, f, q, 200)
	if err := os.Chmod(prog, 0o775); err != nil {
		t.Fatal(err)
	}
	if b := callUI(t, f, f.token, "/api/games/play", rowPlay(t, f, "G", prog), 400); !strings.Contains(string(b), "chmod go-w") || rec.count() != 1 {
		t.Fatalf("a group-writable program at Play: %s", b)
	}
	callUI(t, f, f.token, "/api/games/add", gameBody("H", prog, nil), 400)
	// The program is fine again, but its folder can be changed by its group: refused at Play and at save.
	os.Chmod(prog, 0o755)
	dir := filepath.Dir(prog)
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if b := callUI(t, f, f.token, "/api/games/play", rowPlay(t, f, "G", prog), 400); !strings.Contains(string(b), "folder "+dir) || rec.count() != 1 {
		t.Fatalf("a program in a group-writable folder at Play: %s", b)
	}
	callUI(t, f, f.token, "/api/games/add", gameBody("H", prog, nil), 400)
	if err := os.Chmod(dir, os.ModeSticky|0o777); err != nil {
		t.Fatal(err)
	}
	callUI(t, f, f.token, "/api/games/add", gameBody("H", prog, nil), 200) // a sticky folder, as /tmp
}

// The per-game option lets Play start a program in a folder others can change. A refusal without it names the folder and
// the option; only the Games form sets it; the confirmation says it is on; and turning it on or off asks again.
func TestGameProgramAllowShared(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	f, rec := playFixture(t)
	prog := makeProgram(t, "game")
	dir := filepath.Dir(prog)
	if err := os.Chmod(dir, 0o777); err != nil { // as a wide-open NTFS or exFAT mount
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	b := callUI(t, f, f.token, "/api/games/add", gameBody("G", prog, nil), 400)
	if !strings.Contains(string(b), "folder "+dir) || !strings.Contains(string(b), games.AllowSharedOption) {
		t.Fatalf("the refusal does not name the folder and the option: %s", b)
	}
	// The option needs a program.
	none := gameBody("G", "", nil)
	none["allow_shared"] = true
	if b := callUI(t, f, f.token, "/api/games/add", none, 400); !strings.Contains(string(b), "needs a program") {
		t.Fatalf("the option without a program: %s", b)
	}
	// With the option on, the program saves; the option does not excuse a file that cannot run.
	plain := filepath.Join(dir, "plain")
	os.WriteFile(plain, []byte("x"), 0o644)
	bad := gameBody("P", plain, nil)
	bad["allow_shared"] = true
	if b := callUI(t, f, f.token, "/api/games/add", bad, 400); !strings.Contains(string(b), "chmod +x") {
		t.Fatalf("the option excused a file without the executable bit: %s", b)
	}
	on := gameBody("G", prog, []string{"a b"})
	on["allow_shared"] = true
	callUI(t, f, f.token, "/api/games/add", on, 200)
	if l := gameState(t, f); len(l.Entries) != 1 || !l.Entries[0].AllowShared {
		t.Fatalf("saved %+v", l.Entries)
	}
	shown := rowPlay(t, f, "G", prog)
	a := pressPlay(t, f, shown, 200)
	if a.Confirm == "" || !a.Shared || rec.count() != 0 {
		t.Fatalf("the confirmation does not say the option is on: %+v", a)
	}
	shown["confirm"] = a.Confirm
	if pressPlay(t, f, shown, 200); rec.count() != 1 {
		t.Fatal("a confirmed program with the option on did not start")
	}
	// Turning it off clears the confirmation, refuses the page that showed it on, and Play is refused again with the hint.
	off := gameBody("G", prog, []string{"a b"})
	off["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", off, 400) // the folder is still open, so the strict check refuses the save
	os.Chmod(dir, 0o700)
	callUI(t, f, f.token, "/api/games/add", off, 200)
	if l, _ := games.Load(games.PathFor(f.server.opts.ConfigPath)); l.Entries[0].AllowShared || l.Entries[0].Confirmed != nil {
		t.Fatalf("turning the option off kept the confirmation: %+v", l.Entries[0])
	}
	shown["confirm"] = ""
	if b := callUI(t, f, f.token, "/api/games/play", shown, 400); !strings.Contains(string(b), "changed since this page showed it") || !strings.Contains(string(b), "allows a program others can change") || rec.count() != 1 {
		t.Fatalf("a page that showed the option on: %s", b)
	}
	strict := rowPlay(t, f, "G", prog)
	if got := pressPlay(t, f, strict, 200); got.Confirm == "" || got.Shared || got.Confirm == a.Confirm {
		t.Fatalf("turning the option off did not ask again: %+v", got)
	}
	// Turning it back on asks again too, even though the program and arguments are the same.
	strict["confirm"] = pressPlay(t, f, strict, 200).Confirm
	pressPlay(t, f, strict, 200)
	on["replace"] = "G"
	callUI(t, f, f.token, "/api/games/add", on, 200)
	if l, _ := games.Load(games.PathFor(f.server.opts.ConfigPath)); !l.Entries[0].AllowShared || l.Entries[0].Confirmed != nil {
		t.Fatalf("turning the option on kept the confirmation: %+v", l.Entries[0])
	}
	if got := pressPlay(t, f, rowPlay(t, f, "G", prog), 200); got.Confirm == "" || !got.Shared || rec.count() != 2 {
		t.Fatalf("turning the option on did not ask again: %+v, %d starts", got, rec.count())
	}
	// A request can never carry a confirmation in alongside the option.
	forged := gameBody("H", prog, nil)
	forged["allow_shared"] = true
	forged["program_confirmed"] = map[string]any{"path": prog}
	callUI(t, f, f.token, "/api/games/add", forged, 400)
}

// Play remembers, per title, the game it last started, beside games.json and across restarts. Asking to confirm a program
// records nothing; a removed or renamed game, or an unreadable file, falls back to no record.
func TestGamePlayRemembersTheLastGamePerTitle(t *testing.T) {
	f, rec := playFixture(t)
	first, second := makeProgram(t, "first"), makeProgram(t, "second")
	callUI(t, f, f.token, "/api/games/add", gameBody("First", first, nil), 200)
	callUI(t, f, f.token, "/api/games/add", gameBody("Second", second, nil), 200)
	lastPath := games.LastPathFor(f.server.opts.ConfigPath)
	if got := gameState(t, f).LastUsed; got == nil || len(got) != 0 {
		t.Fatalf("last used before any Play: %v", got)
	}

	a := pressPlay(t, f, rowPlay(t, f, "Second", second), 200)
	if a.Confirm == "" || len(gameState(t, f).LastUsed) != 0 {
		t.Fatal("a Play that only asked to confirm was remembered")
	}
	if _, err := os.Stat(lastPath); !os.IsNotExist(err) {
		t.Fatalf("the last-used file was written before a start: %v", err)
	}
	ok := rowPlay(t, f, "Second", second)
	ok["confirm"] = a.Confirm
	pressPlay(t, f, ok, 200)
	if rec.count() != 1 || gameState(t, f).LastUsed["NPWR00860_00"] != "Second" {
		t.Fatalf("after starting Second: %d starts, %v", rec.count(), gameState(t, f).LastUsed)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(lastPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("last-used file: %v %v", fi, err)
		}
	}
	// Kept across a restart of the app.
	if got := newGameStore(f.server.opts.ConfigPath).view(f.server.servers).LastUsed; got["NPWR00860_00"] != "Second" {
		t.Fatalf("after a restart: %v", got)
	}
	// Remembering never confirms: First still asks before it starts.
	if got := pressPlay(t, f, rowPlay(t, f, "First", first), 200); got.Confirm == "" || rec.count() != 1 {
		t.Fatalf("First started without its confirmation: %+v", got)
	}
	// Renaming the remembered game drops the record.
	edit := gameBody("Renamed", second, nil)
	edit["replace"] = "Second"
	callUI(t, f, f.token, "/api/games/add", edit, 200)
	if got := gameState(t, f).LastUsed; len(got) != 0 {
		t.Fatalf("a renamed game is still last used: %v", got)
	}
	// An unreadable file counts as no record and is replaced at the next start.
	if err := os.WriteFile(lastPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := newGameStore(f.server.opts.ConfigPath).view(f.server.servers); len(got.LastUsed) != 0 || got.Error != "" || len(got.Entries) != 2 {
		t.Fatalf("an unreadable last-used file: %+v", got)
	}
	f.server.games.mu.Lock()
	f.server.games.last = games.LastUsed{} // as a restart with that file leaves it
	f.server.games.mu.Unlock()
	pressPlay(t, f, rowPlay(t, f, "Renamed", second), 200) // confirmed before the rename: same program and arguments
	if rec.count() != 2 || gameState(t, f).LastUsed["NPWR00860_00"] != "Renamed" {
		t.Fatalf("after starting Renamed: %d starts, %v", rec.count(), gameState(t, f).LastUsed)
	}
	if u, err := games.LoadLastUsed(lastPath); err != nil || u["NPWR00860_00"] != "Renamed" {
		t.Fatalf("the unreadable file was not replaced: %v %v", u, err)
	}
	// Removing it falls back to no record.
	callUI(t, f, f.token, "/api/games/remove", map[string]string{"name": "Renamed"}, 200)
	if got := gameState(t, f).LastUsed; len(got) != 0 {
		t.Fatalf("a removed game is still last used: %v", got)
	}
}
