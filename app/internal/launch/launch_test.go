package launch

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestEnvStripsEveryPSNRVariableAndAddsCheckedOnes(t *testing.T) {
	base := []string{"HOME=/home/me", "PSNR_SERVER=evil.example:1", "psnr_room=9", "Psnr_Title=X", "PSNR_EXTRA=1", "PSNR_=", "PATH=/bin", "NOT_PSNR_SERVER=keep", "=C:=C:\\",
		"PSNR_FLAG", "PSNR=keep", "PSN_R=keep", "X=PSNR_ROOM=1", "PsNr_mixed=1"}
	got, err := Env(base, Values{Server: "play.example.org:36100", Title: "NPWR00860_00", Room: "42"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"HOME=/home/me", "PATH=/bin", "NOT_PSNR_SERVER=keep", "=C:=C:\\", "PSNR=keep", "PSN_R=keep", "X=PSNR_ROOM=1", "PSNR_SERVER=play.example.org:36100", "PSNR_TITLE=NPWR00860_00", "PSNR_ROOM=42"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env = %q\nwant %q", got, want)
	}
	// Title and room are set only when given.
	got, err = Env(base, Values{Server: "[2001:db8::1]:36101"})
	joined := "\n" + strings.Join(got, "\n")
	if err != nil || !reflect.DeepEqual(got[len(got)-1:], []string{"PSNR_SERVER=[2001:db8::1]:36101"}) || strings.Contains(joined, "\nPSNR_TITLE") || strings.Contains(joined, "\nPSNR_ROOM") {
		t.Fatalf("Env without title and room = %q %v", got, err)
	}
	if base[1] != "PSNR_SERVER=evil.example:1" {
		t.Fatal("Env changed its input")
	}
}

func TestEnvRefusesBadValues(t *testing.T) {
	good := Values{Server: "play.example.org:36100", Title: "NPWR00860_00", Room: "42"}
	for name, change := range map[string]func(*Values){
		"no server":         func(v *Values) { v.Server = "" },
		"no port":           func(v *Values) { v.Server = "play.example.org" },
		"port 0":            func(v *Values) { v.Server = "play.example.org:0" },
		"port too big":      func(v *Values) { v.Server = "play.example.org:65536" },
		"port not decimal":  func(v *Values) { v.Server = "play.example.org:0x10" },
		"upper case host":   func(v *Values) { v.Server = "Play.example.org:36100" },
		"shell in host":     func(v *Values) { v.Server = "$(id).example.org:1" },
		"space in host":     func(v *Values) { v.Server = "a b:1" },
		"newline in host":   func(v *Values) { v.Server = "a\nPSNR_ROOM=1:1" },
		"underscore host":   func(v *Values) { v.Server = "a_b.example:1" },
		"bare IPv6":         func(v *Values) { v.Server = "2001:db8::1:36100" },
		"odd IPv4":          func(v *Values) { v.Server = "127.1:36100" },
		"short title":       func(v *Values) { v.Title = "SYNTH" },
		"lower title":       func(v *Values) { v.Title = "npwr00860_00" },
		"long title":        func(v *Values) { v.Title = "NPWR00860_000" },
		"title with =":      func(v *Values) { v.Title = "NPWR=0860_00" },
		"room 0":            func(v *Values) { v.Room = "0" },
		"room leading zero": func(v *Values) { v.Room = "042" },
		"room too big":      func(v *Values) { v.Room = "4294967296" },
		"room signed":       func(v *Values) { v.Room = "-1" },
		"room with text":    func(v *Values) { v.Room = "42 x" },
	} {
		v := good
		change(&v)
		if env, err := Env([]string{"A=1"}, v); err == nil || env != nil {
			t.Errorf("%s: accepted %q", name, env)
		}
	}
	if _, err := Env(nil, Values{Server: "192.0.2.1:1", Room: "4294967295"}); err != nil {
		t.Errorf("the largest room was refused: %v", err)
	}
}

func TestCmdHasNoShellNoInputAndExactArgs(t *testing.T) {
	prog := "/games/my game/run"
	if runtime.GOOS == "windows" {
		prog = `C:\Games\my game\run.exe`
	}
	cmd, err := Command{Program: prog, Args: []string{"a b", "$(id)", "--x=1;y"}, Env: []string{"PSNR_SERVER=h:1"}}.Cmd()
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != prog || !reflect.DeepEqual(cmd.Args, []string{prog, "a b", "$(id)", "--x=1;y"}) || !reflect.DeepEqual(cmd.Env, []string{"PSNR_SERVER=h:1"}) {
		t.Fatalf("cmd %q %q %q", cmd.Path, cmd.Args, cmd.Env)
	}
	if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil || cmd.Dir != filepath.Dir(prog) || cmd.SysProcAttr == nil {
		t.Fatalf("cmd not detached with no input and discarded output: %+v", cmd)
	}
	if _, err := (Command{Program: "run"}).Cmd(); err == nil {
		t.Error("a relative program was accepted")
	}
}

// A real start on this computer: the program gets exactly its arguments and the PSNR_ values, and no inherited PSNR_ one.
func TestStartRunsTheProgramDirectly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a #! script")
	}
	sh := "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		t.Skip("no /bin/sh")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	prog := filepath.Join(dir, "game with space")
	script := "#!" + sh + "\nexec >\"" + out + ".tmp\"\nprintf '%s\\n' \"$#\" \"$@\" \"$(pwd -P)\"\nenv | grep '^PSNR_' | sort\nmv \"" + out + ".tmp\" \"" + out + "\"\n"
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PSNR_ROOM", "666")
	env, err := Env(os.Environ(), Values{Server: "127.0.0.1:36100", Title: "NPWR00860_00"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(Command{Program: prog, Args: []string{"a b", "$(touch pwned)"}, Env: env}); err != nil {
		t.Fatal(err)
	}
	var b []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err = os.ReadFile(out); err == nil {
			break
		}
	}
	real, _ := filepath.EvalSymlinks(dir)
	want := "2\na b\n$(touch pwned)\n" + real + "\nPSNR_SERVER=127.0.0.1:36100\nPSNR_TITLE=NPWR00860_00\n"
	if string(b) != want {
		t.Fatalf("the program saw:\n%s\nwant:\n%s", b, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("an argument was run by a shell")
	}
}

// helperOut, when set, makes the test binary act as a game: it writes what it sees there and exits.
const helperOut = "LAUNCH_TEST_HELPER_OUT"

func TestMain(m *testing.M) {
	if out := os.Getenv(helperOut); out != "" {
		os.Exit(helper(out))
	}
	os.Exit(m.Run())
}

// helper lists its open file descriptors from /proc/self/fd (read with plain system calls, so nothing else is opened)
// and its PSNR_ variables, one per line.
func helper(out string) int {
	fds, err := openFDs()
	if err != nil {
		return 2
	}
	var lines []string
	for _, fd := range fds {
		lines = append(lines, "fd "+fd)
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(kv), "PSNR") {
			lines = append(lines, "env "+kv)
		}
	}
	lines = append(lines, fmt.Sprintf("args %q", os.Args[1:]))
	if os.WriteFile(out+".tmp", []byte(strings.Join(lines, "\n")+"\n"), 0o600) != nil || os.Rename(out+".tmp", out) != nil {
		return 3
	}
	return 0
}

// A real start of a small program (this test binary): its environment holds exactly the PSNR_ values Play set, and it
// has no file descriptors from the app beyond 0, 1 and 2.
func TestStartedProgramGetsNoStrayFDsOrVariables(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skip("no /proc/self/fd here")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "seen")
	// Open files and a pipe in the app, as it has while serving: none may reach the game.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	t.Setenv("PSNR_ROOM", "666")
	t.Setenv("psnr_server", "evil.example:1")
	t.Setenv(helperOut, out)
	env, err := Env(os.Environ(), Values{Server: "127.0.0.1:36100", Title: "NPWR00860_00", Room: "7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(Command{Program: self, Args: []string{"-test.run=^$", "a b"}, Env: env}); err != nil {
		t.Fatal(err)
	}
	var b []byte
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err = os.ReadFile(out); err == nil {
			break
		}
	}
	want := "fd 0\nfd 1\nfd 2\nenv PSNR_SERVER=127.0.0.1:36100\nenv PSNR_TITLE=NPWR00860_00\nenv PSNR_ROOM=7\nargs [\"-test.run=^$\" \"a b\"]\n"
	if string(b) != want {
		t.Fatalf("the program saw:\n%s\nwant:\n%s", b, want)
	}
}
