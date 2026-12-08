package games

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeInfo is a file as a stat function reports it.
type fakeInfo struct {
	mode fs.FileMode
	size int64
	uid  int
}

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Unix(1700000000, 5) }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func fakeStat(files map[string]fs.FileMode) func(string) (fs.FileInfo, error) {
	return func(p string) (fs.FileInfo, error) {
		m, ok := files[p]
		if !ok {
			return nil, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
		}
		return fakeInfo{mode: m, size: 10}, nil
	}
}

func TestProgramPathRules(t *testing.T) {
	for _, tc := range []struct {
		path, goos string
		ok         bool
	}{
		{"/home/me/games/game", "linux", true},
		{"/opt/My Game/run.sh", "linux", true},
		{"game", "linux", false},
		{"./game", "linux", false},
		{"games/game", "linux", false},
		{"~/game", "linux", false},
		{"/", "linux", false},
		{"/home/me/../me/game", "linux", false},
		{"/home/me/./game", "linux", false},
		{"/home//me/game", "linux", false},
		{"/home/me/game/", "linux", false},
		{"/home/me/ga\nme", "linux", false},
		{"/home/me/ga\u202eme", "linux", false},
		{"/" + strings.Repeat("a", MaxProgramBytes), "linux", false},
		{"", "linux", false},
		{`C:\Games\game.exe`, "windows", true},
		{`d:\Games\GAME.EXE`, "windows", true},
		{`C:\Games\game.bat`, "windows", false},
		{`C:\Games\game.cmd`, "windows", false},
		{`C:\Games\game.ps1`, "windows", false},
		{`C:\Games\game`, "windows", false},
		{`C:\Games\game.exe.lnk`, "windows", false},
		{`C:Games\game.exe`, "windows", false},
		{`Games\game.exe`, "windows", false},
		{`\\server\share\game.exe`, "windows", false},
		{`\\?\C:\Games\game.exe`, "windows", false},
		{`C:/Games/game.exe`, "windows", false},
		{`C:\Games\..\game.exe`, "windows", false},
		{`C:\Games\\game.exe`, "windows", false},
		{"/home/me/game.exe", "windows", false},
		{`C:\Games\game.exe:stream`, "windows", false},
		{`C:\Games\a:b\game.exe`, "windows", false},
		{`C:\CON\game.exe`, "windows", false},
		{`C:\Games\con.exe`, "windows", false},
		{`C:\Games\NUL.txt\game.exe`, "windows", false},
		{`C:\Games\aux .exe`, "windows", false},
		{`C:\Games\COM1.exe`, "windows", false},
		{`C:\Games\lpt9.exe`, "windows", false},
		{`C:\Games\conin$.exe`, "windows", false},
		{`C:\Games.\game.exe`, "windows", false},
		{`C:\Games \game.exe`, "windows", false},
		{`C:\Games\game.exe.`, "windows", false},
		{`C:\Games\game.exe `, "windows", false},
		{`C:\Games\COM0.exe`, "windows", true},
		{`C:\Games\CONSOLE.exe`, "windows", true},
		{`C:\Games\Contra\game.exe`, "windows", true},
		{`C:\Games\my.game.v2\game.exe`, "windows", true},
	} {
		if err := ProgramPath(tc.path, tc.goos); (err == nil) != tc.ok {
			t.Errorf("ProgramPath(%q, %s) = %v, want ok %v", tc.path, tc.goos, err, tc.ok)
		}
	}
}

// resolver resolves a path through links (a path to where it leads), and any other path to itself.
func resolver(links map[string]string) func(string) (string, error) {
	return func(p string) (string, error) {
		if to, ok := links[p]; ok {
			return to, nil
		}
		return p, nil
	}
}

func ownedBy(uid int) func(fs.FileInfo) (int, bool) {
	return func(fs.FileInfo) (int, bool) { return uid, true }
}

func TestCheckProgramLooksAtTheFile(t *testing.T) {
	stat := fakeStat(map[string]fs.FileMode{
		"/":                   fs.ModeDir | 0o755,
		"/g":                  fs.ModeDir | 0o755,
		"/g/game":             0o755,
		"/g/private":          0o700,
		"/g/plain":            0o644,
		"/g/groupw":           0o775,
		"/g/otherw":           0o757,
		"/g/dir":              fs.ModeDir | 0o755,
		"/g/dev":              fs.ModeDevice | 0o755,
		`C:\Games\game.exe`:   0o666, // Windows has no executable bit or owner check
		`C:\Games\folder.exe`: fs.ModeDir,
		`C:\Games\real.bat`:   0o666,
	})
	links := resolver(map[string]string{"/g/link": "/g/game", "/g/link-dir": "/g/dir", "/g/link-rel": "g/game", `C:\Games\link.exe`: `C:\Games\real.bat`})
	for _, tc := range []struct {
		path, goos, want, real string
	}{
		{"/g/game", "linux", "", "/g/game"},
		{"/g/private", "linux", "", "/g/private"},
		{"/g/link", "linux", "", "/g/game"},
		{"/g/plain", "linux", "chmod +x", ""},
		{"/g/groupw", "linux", "chmod go-w", ""},
		{"/g/otherw", "linux", "chmod go-w", ""},
		{"/g/dir", "linux", "not a regular file", ""},
		{"/g/link-dir", "linux", "/g/dir is not a regular file", ""},
		{"/g/link-rel", "linux", "leads to g/game", ""},
		{"/g/dev", "linux", "not a regular file", ""},
		{"/g/missing", "linux", "no file at /g/missing", ""},
		{"g/game", "linux", "full path", ""},
		{`C:\Games\game.exe`, "windows", "", `C:\Games\game.exe`},
		{`C:\Games\folder.exe`, "windows", "not a regular file", ""},
		{`C:\Games\game.bat`, "windows", ".exe", ""},
		{`C:\Games\link.exe`, "windows", ".exe", ""},
	} {
		real, fi, err := CheckProgram(tc.path, tc.goos, false, links, stat, ownedBy(1000), 1000)
		if tc.want == "" && (err != nil || fi == nil || real != tc.real) || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("CheckProgram(%q, %s) = %q, %v, want %q", tc.path, tc.goos, real, err, tc.want)
		}
	}
	none := resolver(nil)
	denied := func(string) (fs.FileInfo, error) { return nil, fs.ErrPermission }
	if _, _, err := CheckProgram("/g/game", "linux", false, none, denied, ownedBy(1000), 1000); err == nil {
		t.Error("an unreadable program was accepted")
	}
	missing := func(string) (string, error) { return "", fs.ErrNotExist }
	if _, _, err := CheckProgram("/g/game", "linux", false, missing, stat, ownedBy(1000), 1000); err == nil {
		t.Error("a path that does not resolve was accepted")
	}
	// Owner: the app's user or root only, on systems other than Windows.
	for uid, ok := range map[int]bool{1000: true, 0: true, 1001: false, 65534: false} {
		if _, _, err := CheckProgram("/g/game", "linux", false, none, stat, ownedBy(uid), 1000); (err == nil) != ok {
			t.Errorf("owner %d: %v", uid, err)
		}
	}
	if _, _, err := CheckProgram(`C:\Games\game.exe`, "windows", false, none, stat, ownedBy(1001), -1); err != nil {
		t.Errorf("Windows checked an owner: %v", err)
	}
}

// On this computer: a real directory, a link to one, a file without the executable bit and one others may write are
// refused; a link to a program is resolved.
func TestCheckLocalProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the executable bit and these paths are for other systems; the Windows rules are tested above")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	game, plain, open, link, gameLink := filepath.Join(dir, "game"), filepath.Join(dir, "plain"), filepath.Join(dir, "open"), filepath.Join(dir, "link"), filepath.Join(dir, "game-link")
	os.WriteFile(game, []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(plain, []byte("x"), 0o644)
	os.WriteFile(open, []byte("x"), 0o755)
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(game, gameLink); err != nil {
		t.Fatal(err)
	}
	if real, _, err := CheckLocalProgram(game, false); err != nil || real != game {
		t.Errorf("a program was refused: %q %v", real, err)
	}
	if real, _, err := CheckLocalProgram(gameLink, false); err != nil || real != game {
		t.Errorf("a link to a program resolved to %q, %v; want %q", real, err, game)
	}
	for _, bad := range []string{plain, open, dir, link, filepath.Join(dir, "missing"), "game"} {
		if _, _, err := CheckLocalProgram(bad, false); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	// The per-game option accepts the file others may write, and nothing else.
	if real, _, err := CheckLocalProgram(open, true); err != nil || real != open {
		t.Errorf("a writable program with the option on: %q %v", real, err)
	}
	for _, bad := range []string{plain, dir, link, filepath.Join(dir, "missing"), "game"} {
		if _, _, err := CheckLocalProgram(bad, true); err == nil {
			t.Errorf("%s was accepted with the option on", bad)
		}
	}
}

func testProgram() string {
	if runtime.GOOS == "windows" {
		return `C:\Games\game.exe`
	}
	return "/games/game"
}

func TestEntryProgramAndArgs(t *testing.T) {
	prog := testProgram()
	var l List
	if err := l.Add(Entry{Name: "A", Server: "h:1", Program: " " + prog + " ", Args: []string{"--fullscreen", "a b", "$(x)"}}); err != nil {
		t.Fatal(err)
	}
	if e := l.Entries[0]; e.Program != prog || !reflect.DeepEqual(e.Args, []string{"--fullscreen", "a b", "$(x)"}) {
		t.Fatalf("stored %+v", e)
	}
	many := make([]string, MaxArgs+1)
	for i := range many {
		many[i] = "x"
	}
	for name, e := range map[string]Entry{
		"args without program": {Name: "B", Server: "h:1", Args: []string{"x"}},
		"relative program":     {Name: "B", Server: "h:1", Program: "game"},
		"empty argument":       {Name: "B", Server: "h:1", Program: prog, Args: []string{""}},
		"control in argument":  {Name: "B", Server: "h:1", Program: prog, Args: []string{"a\nb"}},
		"long argument":        {Name: "B", Server: "h:1", Program: prog, Args: []string{strings.Repeat("a", MaxArgBytes+1)}},
		"too many arguments":   {Name: "B", Server: "h:1", Program: prog, Args: many},
	} {
		if err := l.Add(e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A confirmation is kept while the program path and its arguments stay and dropped when either changes; Normalize drops
// one for another path or other arguments, and the stamp must match in full to count.
func TestConfirmationFollowsTheProgram(t *testing.T) {
	prog := testProgram()
	key := LaunchKey(Entry{Program: prog})
	stamp := Stamp{Path: prog, Size: 10, ModTime: 99, File: "f", Launch: key}
	var l List
	if err := l.Add(Entry{Name: "A", Server: "h:1", Program: prog}); err != nil {
		t.Fatal(err)
	}
	l.Entries[0].Confirmed = &stamp
	if !l.Entries[0].ConfirmedFor(stamp) {
		t.Fatal("the confirmed stamp does not count")
	}
	for _, other := range []Stamp{{prog, 11, 99, "f", key}, {prog, 10, 98, "f", key}, {prog + "x", 10, 99, "f", key}, {prog, 10, 99, "g", key}, {prog, 10, 99, "f", "other"}} {
		if l.Entries[0].ConfirmedFor(other) {
			t.Errorf("stamp %+v counts for %+v", other, stamp)
		}
	}
	// Editing the name or the server keeps the confirmation; editing the arguments alone drops it; editing the program
	// drops it, even back to the same path afterwards.
	if err := l.Replace("A", Entry{Name: "A2", Server: "h:2", Program: prog}); err != nil || !l.Entries[0].ConfirmedFor(stamp) {
		t.Fatalf("an edit that kept the program and arguments dropped its confirmation: %v %+v", err, l.Entries[0])
	}
	if err := l.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: prog, Args: []string{"-x"}}); err != nil || l.Entries[0].Confirmed != nil {
		t.Fatalf("new arguments kept the old confirmation: %v %+v", err, l.Entries[0])
	}
	withArgs := Stamp{Path: prog, Size: 10, ModTime: 99, File: "f", Launch: LaunchKey(l.Entries[0])}
	l.Entries[0].Confirmed = &withArgs
	for _, args := range [][]string{nil, {"-y"}, {"-x", "-y"}, {"-x "}} {
		next := List{Entries: append([]Entry(nil), l.Entries...)}
		if err := next.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: prog, Args: args}); err != nil || next.Entries[0].Confirmed != nil {
			t.Fatalf("arguments %q kept the confirmation for [-x]: %v %+v", args, err, next.Entries[0])
		}
	}
	if err := l.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: prog, Args: []string{"-x"}}); err != nil || !l.Entries[0].ConfirmedFor(withArgs) {
		t.Fatalf("the same arguments dropped the confirmation: %v %+v", err, l.Entries[0])
	}
	other := filepath.Join(filepath.Dir(prog), "other"+filepath.Ext(prog))
	if err := l.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: other}); err != nil || l.Entries[0].Confirmed != nil {
		t.Fatalf("a new program kept the old confirmation: %v %+v", err, l.Entries[0])
	}
	if err := l.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: prog}); err != nil || l.Entries[0].Confirmed != nil {
		t.Fatalf("a changed-back program was still confirmed: %v %+v", err, l.Entries[0])
	}
	// A form can never carry a confirmation in: Replace sets its own.
	forged := stamp
	if err := l.Replace("A2", Entry{Name: "A2", Server: "h:1", Program: prog, Confirmed: &forged}); err != nil || l.Entries[0].Confirmed != nil {
		t.Fatalf("Replace took a confirmation from its input: %v %+v", err, l.Entries[0])
	}
	if err := l.Replace("missing", Entry{Name: "M", Server: "h:1"}); err == nil {
		t.Error("replaced a game that is not in the list")
	}
	l.Add(Entry{Name: "B", Server: "h:1"})
	if err := l.Replace("B", Entry{Name: "A2", Server: "h:1"}); err == nil {
		t.Error("an edit took another game's name")
	}
	if e := Normalize(Entry{Name: "x", Program: prog, Confirmed: &Stamp{Path: "/elsewhere", Launch: key}}); e.Confirmed != nil {
		t.Error("Normalize kept a confirmation for another path")
	}
	if e := Normalize(Entry{Name: "x", Program: prog, Args: []string{"-z"}, Confirmed: &Stamp{Path: prog, Launch: key}}); e.Confirmed != nil {
		t.Error("Normalize kept a confirmation for other arguments")
	}
}

// A list is written as version 3 only while a game has a program; version 2 and 1 files never carry one.
func TestProgramFileVersion(t *testing.T) {
	prog := testProgram()
	l := List{Entries: []Entry{{Name: "A", Server: "h:1", TitleID: "NPWR00860_00"}}}
	if b, _ := l.Marshal(); !strings.Contains(string(b), `"version": 2`) || strings.Contains(string(b), "program") {
		t.Fatalf("no program wrote %s", b)
	}
	l.Entries[0].Program, l.Entries[0].Args = prog, []string{"-x"}
	l.Entries[0].Confirmed = &Stamp{Path: prog, Size: 1, ModTime: 2, Launch: LaunchKey(l.Entries[0])}
	b, err := l.Marshal()
	if err != nil || !strings.Contains(string(b), `"version": 3`) {
		t.Fatalf("a program wrote %s %v", b, err)
	}
	back, err := Parse(strings.NewReader(string(b)))
	if err != nil || !reflect.DeepEqual(back.Entries, l.Entries) {
		t.Fatalf("round trip: %v %+v", err, back)
	}
	quoted := strings.ReplaceAll(prog, `\`, `\\`)
	for _, in := range []string{
		`{"version":2,"games":[{"name":"A","server":"h:1","program":"` + quoted + `"}]}`,
		`{"version":2,"games":[{"name":"A","server":"h:1","args":[]}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","program":"game"}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","args":["x"]}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","program":"` + quoted + `","program_confirmed":{"path":"/other","size":1,"mtime_ns":2}}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","program_confirmed":{"path":"` + quoted + `","size":1,"mtime_ns":2}}]}`,
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("accepted %s", in)
		}
	}
	// A confirmation whose launch key does not match (arguments edited by hand, or a key from an earlier build) is
	// dropped, not a reason to refuse the whole list: that game asks again and the others stay.
	for _, launch := range []string{LaunchKey(Entry{Program: prog}), "0123456789abcdef01234567", ""} {
		in := `{"version":3,"games":[{"name":"A","server":"h:1","program":"` + quoted + `","args":["-x"],"program_confirmed":{"path":"` + quoted + `","size":1,"mtime_ns":2,"launch":"` + launch + `"}},{"name":"B","server":"h:1"}]}`
		back, err := Parse(strings.NewReader(in))
		if err != nil || len(back.Entries) != 2 || back.Entries[0].Confirmed != nil || back.Entries[0].Program != prog {
			t.Errorf("stale launch %q: %v %+v", launch, err, back)
		}
	}
}

func TestStampTokenAndLaunchKey(t *testing.T) {
	a := Stamp{"/p", 7, 1700000000000000005, "dev 1 ino 2 ctime 3.000000004", "k"}
	if a.Token() == "" || len(a.Token()) != 24 {
		t.Fatalf("token %q", a.Token())
	}
	for _, b := range []Stamp{{"/q", 7, a.ModTime, a.File, "k"}, {"/p", 8, a.ModTime, a.File, "k"}, {"/p", 7, a.ModTime + 1, a.File, "k"}, {"/p", 7, a.ModTime, "dev 1 ino 3 ctime 3.000000004", "k"}, {"/p", 7, a.ModTime, a.File, "k2"}} {
		if b.Token() == a.Token() {
			t.Errorf("%+v has the same token as %+v", b, a)
		}
	}
	e := Entry{Program: "/g", Args: []string{"a b"}}
	for _, other := range []Entry{{Program: "/g"}, {Program: "/g", Args: []string{"a", "b"}}, {Program: "/g", Args: []string{"a b", ""}}, {Program: "/h", Args: []string{"a b"}}} {
		if LaunchKey(other) == LaunchKey(e) {
			t.Errorf("%+v has the launch key of %+v", other, e)
		}
	}
	if LaunchKey(e) != LaunchKey(Entry{Name: "other", Program: "/g", Args: []string{"a b"}}) {
		t.Error("the launch key depends on more than the program and its arguments")
	}
	// The fields are length-prefixed: no choice of bytes, even ones validation refuses, makes two entries share a key.
	keys := map[string]Entry{}
	for _, x := range []Entry{
		{Program: "/g"}, {Program: "/g", Args: []string{}}, {Program: "/g\x00a"}, {Program: "/g", Args: []string{"a"}},
		{Program: "/g", Args: []string{"a\x00b"}}, {Program: "/g", Args: []string{"a", "b"}}, {Program: "/g", Args: []string{"ab"}},
		{Program: "/g", Args: []string{"a\x01allow shared"}}, {Program: "/g", Args: []string{"a"}, AllowShared: true},
		{Program: "/g\x01"}, {Program: "/g", AllowShared: true}, {Program: ""}, {Program: "", AllowShared: true},
	} {
		k := LaunchKey(x)
		if prev, ok := keys[k]; ok && !(len(prev.Args) == 0 && len(x.Args) == 0 && prev.Program == x.Program && prev.AllowShared == x.AllowShared) {
			t.Errorf("%+v and %+v share the launch key %s", prev, x, k)
		}
		keys[k] = x
	}
}

// Text that would not show as what it is, in a path or an argument, is refused: line and paragraph separators and the
// invisible default-ignorable characters, besides control and text-direction ones.
func TestProgramAndArgumentsRefuseUnseenCharacters(t *testing.T) {
	prog := testProgram()
	for _, r := range []rune{0x2028, 0x2029, 0x00AD, 0x034F, 0x180E, 0x200B, 0x200C, 0x200D, 0x2060, 0x2061, 0x2064, 0xFEFF, 0xFE00, 0xFE0F, 0xE0100, 0xE01EF, 0x202E, 0x2066, 0x0007, 0x0085} {
		c := string(r)
		for _, goos := range []string{"linux", "windows"} {
			path := "/games/ga" + c + "me"
			if goos == "windows" {
				path = `C:\Games\ga` + c + "me.exe"
			}
			if err := ProgramPath(path, goos); err == nil {
				t.Errorf("%s: a path with U+%04X was accepted", goos, r)
			}
		}
		if err := checkArgs([]string{"--name=a" + c + "b"}); err == nil {
			t.Errorf("an argument with U+%04X was accepted", r)
		}
		var l List
		if err := l.Add(Entry{Name: "A", Server: "h:1", Program: prog, Args: []string{"x" + c}}); err == nil {
			t.Errorf("a game with U+%04X in an argument was added", r)
		}
	}
	// Ordinary letters, marks and symbols stay accepted.
	for _, ok := range []string{"caf\u00e9", "e\u0301", "\u65e5\u672c", "\u2764", "a-b_c.d"} {
		if err := checkArgs([]string{ok}); err != nil {
			t.Errorf("argument %q: %v", ok, err)
		}
		if err := ProgramPath("/games/"+ok, "linux"); err != nil {
			t.Errorf("path with %q: %v", ok, err)
		}
	}
}

// The stamp of a real file changes when the file is written to with the same size and its modification time put back,
// and when another file of the same size and time is put in its place; it stays the same when nothing changed.
func TestStampSeesASameSizeSwap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "game")
	if err := os.WriteFile(path, []byte("aaaa"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(path, old, old)
	stampNow := func() Stamp {
		t.Helper()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := StampOf(Entry{Program: path}, path, fi)
		if err != nil || s.File == "" {
			t.Fatalf("StampOf: %+v %v", s, err)
		}
		return s
	}
	first := stampNow()
	if again := stampNow(); again != first {
		t.Fatalf("an unchanged file changed its stamp: %+v %+v", first, again)
	}
	time.Sleep(20 * time.Millisecond) // let the change time move on file systems with coarse clocks
	// Written in place, same size, modification time put back.
	if err := os.WriteFile(path, []byte("bbbb"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(path, old, old)
	second := stampNow()
	if second.Size != first.Size || second.ModTime != first.ModTime || second == first {
		t.Fatalf("an in-place same-size write was not seen: %+v %+v", first, second)
	}
	// Replaced by another file of the same size and time.
	other := filepath.Join(dir, "other")
	os.WriteFile(other, []byte("cccc"), 0o755)
	os.Chtimes(other, old, old)
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	third := stampNow()
	if third.Size != first.Size || third.ModTime != first.ModTime || third == second || third == first {
		t.Fatalf("a same-size swap was not seen: %+v %+v", second, third)
	}
}

// On systems other than Windows every folder above the program, up to /, must be one only its owner can change (or have
// the sticky bit, as /tmp does), and belong to the app's user or to root.
func TestCheckProgramLooksAtEveryParentFolder(t *testing.T) {
	const me, other = 1000, 1001
	files := map[string]fakeInfo{
		"/":                    {mode: fs.ModeDir | 0o755},
		"/home":                {mode: fs.ModeDir | 0o755},
		"/home/me":             {mode: fs.ModeDir | 0o700, uid: me},
		"/home/me/game":        {mode: 0o755, uid: me},
		"/home/me/shared":      {mode: fs.ModeDir | 0o775, uid: me},
		"/home/me/shared/game": {mode: 0o755, uid: me},
		"/home/me/open":        {mode: fs.ModeDir | 0o757, uid: me},
		"/home/me/open/game":   {mode: 0o755, uid: me},
		"/tmp":                 {mode: fs.ModeDir | fs.ModeSticky | 0o777},
		"/tmp/game":            {mode: 0o755, uid: me},
		"/home/you":            {mode: fs.ModeDir | 0o755, uid: other},
		"/home/you/game":       {mode: 0o755, uid: me},
		"/srv":                 {mode: fs.ModeDir | 0o777},
		"/srv/me":              {mode: fs.ModeDir | 0o700, uid: me},
		"/srv/me/game":         {mode: 0o755, uid: me},
	}
	stat := func(p string) (fs.FileInfo, error) {
		if f, ok := files[p]; ok {
			return f, nil
		}
		return nil, fs.ErrNotExist
	}
	owner := func(fi fs.FileInfo) (int, bool) { return fi.(fakeInfo).uid, true }
	for path, want := range map[string]string{
		"/home/me/game":        "",
		"/tmp/game":            "",
		"/home/me/shared/game": "folder /home/me/shared can be changed by other users",
		"/home/me/open/game":   "folder /home/me/open can be changed by other users",
		"/home/you/game":       "folder /home/you belongs to another user",
		"/srv/me/game":         "folder /srv can be changed by other users",
	} {
		_, _, err := CheckProgram(path, "linux", false, resolver(nil), stat, owner, me)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("CheckProgram(%s) = %v, want %q", path, err, want)
		}
	}
	// The folders checked are those of the resolved path, not of the link.
	links := resolver(map[string]string{"/home/me/link": "/home/me/shared/game", "/home/me/shared/back": "/home/me/game"})
	if _, _, err := CheckProgram("/home/me/link", "linux", false, links, stat, owner, me); err == nil {
		t.Error("a link from a safe folder into an unsafe one was accepted")
	}
	files["/home/me/shared/back"] = fakeInfo{mode: 0o755, uid: me}
	if real, _, err := CheckProgram("/home/me/shared/back", "linux", false, links, stat, owner, me); err != nil || real != "/home/me/game" {
		t.Errorf("a link from an unsafe folder to a safe program: %q %v", real, err)
	}
	// Windows has no such check.
	if _, _, err := CheckProgram(`C:\Games\game.exe`, "windows", false, resolver(nil), func(string) (fs.FileInfo, error) { return fakeInfo{mode: 0o666}, nil }, owner, -1); err != nil {
		t.Errorf("Windows: %v", err)
	}
}

// AllowShared lifts the owner and write-permission checks on the program and its folders, and nothing else: the path,
// link, regular-file, executable and Windows rules stay. Without it, each such refusal names the path and the option.
func TestAllowSharedLiftsOnlyOwnerAndPermissionChecks(t *testing.T) {
	const me, other = 1000, 1001
	files := map[string]fakeInfo{
		"/":                     {mode: fs.ModeDir | 0o755},
		"/mnt":                  {mode: fs.ModeDir | 0o755},
		"/mnt/ntfs":             {mode: fs.ModeDir | 0o777}, // a wide-open NTFS or exFAT mount
		"/mnt/ntfs/game":        {mode: 0o777, uid: me},
		"/mnt/ntfs/plain":       {mode: 0o666, uid: me},
		"/mnt/ntfs/dir":         {mode: fs.ModeDir | 0o777, uid: me},
		"/home":                 {mode: fs.ModeDir | 0o755},
		"/home/me":              {mode: fs.ModeDir | 0o770, uid: me}, // a group-writable home
		"/home/me/game":         {mode: 0o755, uid: me},
		"/Applications":         {mode: fs.ModeDir | 0o775, uid: 0}, // macOS: the admin group may write
		"/Applications/G.app":   {mode: fs.ModeDir | 0o755, uid: other},
		"/Applications/G.app/g": {mode: 0o755, uid: other},
	}
	stat := func(p string) (fs.FileInfo, error) {
		if f, ok := files[p]; ok {
			return f, nil
		}
		return nil, fs.ErrNotExist
	}
	owner := func(fi fs.FileInfo) (int, bool) { return fi.(fakeInfo).uid, true }
	links := resolver(map[string]string{"/home/me/rel": "mnt/ntfs/game", "/home/me/to-dir": "/mnt/ntfs/dir"})
	for _, tc := range []struct {
		path, strict, allowed, real string
	}{
		{"/mnt/ntfs/game", "/mnt/ntfs/game can be changed by other users", "", "/mnt/ntfs/game"},
		{"/home/me/game", "folder /home/me can be changed by other users", "", "/home/me/game"},
		{"/Applications/G.app/g", "/Applications/G.app/g belongs to another user", "", "/Applications/G.app/g"},
		{"/mnt/ntfs/plain", "chmod +x", "chmod +x", ""},
		{"/mnt/ntfs/dir", "not a regular file", "not a regular file", ""},
		{"/home/me/to-dir", "not a regular file", "not a regular file", ""},
		{"/home/me/rel", "leads to mnt/ntfs/game", "leads to mnt/ntfs/game", ""},
		{"/mnt/ntfs/missing", "no file at", "no file at", ""},
		{"mnt/ntfs/game", "full path", "full path", ""},
	} {
		_, _, err := CheckProgram(tc.path, "linux", false, links, stat, owner, me)
		if err == nil || !strings.Contains(err.Error(), tc.strict) {
			t.Errorf("strict CheckProgram(%s) = %v, want %q", tc.path, err, tc.strict)
		}
		// A refusal the option would lift says so; one it would not lift does not suggest it.
		lifts := tc.allowed == ""
		if err != nil && strings.Contains(err.Error(), AllowSharedOption) != lifts {
			t.Errorf("strict CheckProgram(%s) = %v: mentions the option %v, want %v", tc.path, err, !lifts, lifts)
		}
		real, fi, err := CheckProgram(tc.path, "linux", true, links, stat, owner, me)
		if tc.allowed == "" && (err != nil || fi == nil || real != tc.real) || tc.allowed != "" && (err == nil || !strings.Contains(err.Error(), tc.allowed)) {
			t.Errorf("allowed CheckProgram(%s) = %q, %v, want %q", tc.path, real, err, tc.allowed)
		}
	}
	// Windows rules stay with the option on.
	winStat := func(string) (fs.FileInfo, error) { return fakeInfo{mode: 0o666}, nil }
	for _, bad := range []string{`C:\Games\game.bat`, `\\server\share\game.exe`, `C:\Games\CON.exe`} {
		if _, _, err := CheckProgram(bad, "windows", true, resolver(nil), winStat, owner, -1); err == nil {
			t.Errorf("Windows accepted %s with the option on", bad)
		}
	}
}

// AllowShared is part of the launch key, so turning it on or off drops a confirmation, as a changed argument does; it
// needs a program, needs version 3, and round trips.
func TestAllowSharedIsConfirmedAndSaved(t *testing.T) {
	prog := testProgram()
	strict, shared := Entry{Program: prog}, Entry{Program: prog, AllowShared: true}
	if LaunchKey(strict) == LaunchKey(shared) {
		t.Fatal("the option does not change the launch key")
	}
	var l List
	if err := l.Add(Entry{Name: "A", Server: "h:1", Program: prog}); err != nil {
		t.Fatal(err)
	}
	stamp := Stamp{Path: prog, Size: 10, ModTime: 99, File: "f", Launch: LaunchKey(l.Entries[0])}
	l.Entries[0].Confirmed = &stamp
	if err := l.Replace("A", Entry{Name: "A", Server: "h:1", Program: prog, AllowShared: true}); err != nil || l.Entries[0].Confirmed != nil || !l.Entries[0].AllowShared {
		t.Fatalf("turning the option on kept the confirmation: %v %+v", err, l.Entries[0])
	}
	on := Stamp{Path: prog, Size: 10, ModTime: 99, File: "f", Launch: LaunchKey(l.Entries[0])}
	l.Entries[0].Confirmed = &on
	if err := l.Replace("A", Entry{Name: "A", Server: "h:1", Program: prog, AllowShared: true}); err != nil || !l.Entries[0].ConfirmedFor(on) {
		t.Fatalf("an edit that kept the option dropped the confirmation: %v %+v", err, l.Entries[0])
	}
	if err := l.Replace("A", Entry{Name: "A", Server: "h:1", Program: prog}); err != nil || l.Entries[0].Confirmed != nil {
		t.Fatalf("turning the option off kept the confirmation: %v %+v", err, l.Entries[0])
	}
	if e := Normalize(Entry{Name: "x", Program: prog, Confirmed: &on}); e.Confirmed != nil {
		t.Error("Normalize kept a confirmation given with the option on for an entry with it off")
	}
	if err := l.Add(Entry{Name: "B", Server: "h:1", AllowShared: true}); err == nil {
		t.Error("the option was accepted without a program")
	}

	l = List{Entries: []Entry{{Name: "A", Server: "h:1", Program: prog, AllowShared: true}}}
	l.Entries[0].Confirmed = &Stamp{Path: prog, Size: 1, ModTime: 2, Launch: LaunchKey(l.Entries[0])}
	b, err := l.Marshal()
	if err != nil || !strings.Contains(string(b), `"version": 3`) || !strings.Contains(string(b), `"allow_shared": true`) {
		t.Fatalf("wrote %s %v", b, err)
	}
	if back, err := Parse(strings.NewReader(string(b))); err != nil || !reflect.DeepEqual(back.Entries, l.Entries) {
		t.Fatalf("round trip: %v %+v", err, back)
	}
	if b, _ := (&List{Entries: []Entry{{Name: "A", Server: "h:1", Program: prog}}}).Marshal(); strings.Contains(string(b), "allow_shared") {
		t.Fatalf("the option off is written: %s", b)
	}
	quoted := strings.ReplaceAll(prog, `\`, `\\`)
	for _, in := range []string{
		`{"version":2,"games":[{"name":"A","server":"h:1","allow_shared":true}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","allow_shared":true}]}`,
		`{"version":3,"games":[{"name":"A","server":"h:1","program":"` + quoted + `","allow_shared":"yes"}]}`,
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("accepted %s", in)
		}
	}
	// A confirmation given with the option off does not count for a file that has it on: it is dropped and Play asks again.
	in := `{"version":3,"games":[{"name":"A","server":"h:1","program":"` + quoted + `","allow_shared":true,"program_confirmed":{"path":"` + quoted + `","size":1,"mtime_ns":2,"file":"f","launch":"` + LaunchKey(strict) + `"}}]}`
	if back, err := Parse(strings.NewReader(in)); err != nil || back.Entries[0].Confirmed != nil || !back.Entries[0].AllowShared {
		t.Errorf("option-off confirmation: %v %+v", err, back)
	}
}
