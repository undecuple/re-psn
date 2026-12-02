package history

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func ok(t0 int64, ms int) Sample { return Sample{Time: t0, Status: Reachable, MS: ms, Rooms: 2} }

var base = time.Now().Add(-time.Hour).Unix()

func TestAddKeepsLastTen(t *testing.T) {
	st := &Store{}
	for i := 0; i < 15; i++ {
		if !st.Add("a", ok(base+int64(i), 10+i)) {
			t.Fatal("add refused")
		}
	}
	got := st.Samples("a")
	if len(got) != MaxSamples || got[0].MS != 15 || got[9].MS != 24 {
		t.Fatalf("samples %+v", got)
	}
}

func TestSummaryBestWorstReachable(t *testing.T) {
	st := &Store{}
	st.Add("a", ok(base, 50))
	st.Add("a", Sample{Time: base + 1, Status: Unavailable, Rooms: NoRooms})
	st.Add("a", ok(base+2, 210))
	st.Add("a", ok(base+3, 38))
	want := Summary{Count: 4, Reachable: 3, BestMS: 38, WorstMS: 210}
	if got := st.Summary("a"); got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestSummaryNoSamples(t *testing.T) {
	if got := (&Store{}).Summary("none"); got != (Summary{}) {
		t.Fatalf("got %+v", got)
	}
	st := &Store{}
	st.Add("a", Sample{Time: base, Status: Unavailable})
	if got := st.Summary("a"); got != (Summary{Count: 1}) {
		t.Fatalf("got %+v", got)
	}
}

func TestFailedCheckHasNoMS(t *testing.T) {
	st := &Store{}
	if st.Add("a", Sample{Time: base, Status: Unavailable, MS: 5}) {
		t.Fatal("a failed check with a round trip was accepted")
	}
	if st.Add("a", Sample{Time: base, Status: Reachable, MS: MaxMS + 1}) {
		t.Fatal("a huge round trip was accepted")
	}
	if st.Len() != 0 {
		t.Fatal("refused samples left a server behind")
	}
}

func TestSaveIsAtomicAndMode0600(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	path := filepath.Join(dir, FileName)
	st := &Store{}
	st.Add("a\nb", ok(base, 12))
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", fi.Mode())
		}
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v", fi.Mode())
		}
	}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
	back, err := Load(path)
	if err != nil || len(back.Samples("a\nb")) != 1 || back.Samples("a\nb")[0] != ok(base, 12) {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}

func TestSaveCleansTempOnError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.Mkdir(path, 0o700); err != nil { // a folder in the way makes the rename fail
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, &Store{}); err == nil {
		t.Fatal("save over a folder succeeded")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("temp file left: %v", ents)
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), FileName))
	if err != nil || st == nil || st.Len() != 0 {
		t.Fatalf("%v %v", st, err)
	}
}

func parse(s string) (*Store, error) { return Parse(strings.NewReader(s)) }

func TestLoadRejectsOversizeFile(t *testing.T) {
	big := `{"version":1,"servers":[],"x":"` + strings.Repeat("a", MaxFileBytes) + `"}`
	if _, err := parse(big); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("%v", err)
	}
}

func TestLoadDropsBadSamples(t *testing.T) {
	good := fmt.Sprintf("[%d,1,40,3]", base)
	rows := []string{good, "[1,1,40,3]", fmt.Sprintf("[%d,2,40,3]", base), fmt.Sprintf("[%d,0,5,3]", base),
		fmt.Sprintf("[%d,1,60001,3]", base), fmt.Sprintf("[%d,1,40,201]", base), fmt.Sprintf("[%d,1,40,-2]", base),
		fmt.Sprintf("[%d,1,40]", base), `"x"`, fmt.Sprintf("[%d,1,4.5,3]", base), fmt.Sprintf("[%d,1,99999999999999,3]", base),
		fmt.Sprintf("[%d,1,40,3]", time.Now().Add(48*time.Hour).Unix()), fmt.Sprintf("[%d,0,0,-1]", base)}
	st, err := parse(`{"version":1,"servers":[{"key":"` + HashKey("a") + `","samples":[` + strings.Join(rows, ",") + `]},{"key":"","samples":[]},{"key":"a","samples":[]},{"key":"` + strings.ToUpper(HashKey("b")) + `","samples":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Samples("a"); len(got) != 2 || got[0].MS != 40 || got[1].Rooms != NoRooms {
		t.Fatalf("kept %+v", got)
	}
	if st.Len() != 1 {
		t.Fatal("empty, short or upper-case key kept")
	}
}

func TestLoadUnknownFieldRejected(t *testing.T) {
	for _, s := range []string{`{"version":1,"servers":[],"extra":1}`,
		`{"version":1,"servers":[{"key":"` + HashKey("a") + `","samples":[],"name":"x"}]}`,
		`{"version":1,"servers":[]} {}`, `not json`, `{"version":0,"servers":[]}`} {
		if _, err := parse(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestLoadNewerVersionIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	content := `{"version":2,"servers":[],"future":true}`
	os.WriteFile(path, []byte(content), 0o600)
	st, err := Load(path)
	if !errors.Is(err, ErrNewer) || st != nil {
		t.Fatalf("%v %v", st, err)
	}
	if b, _ := os.ReadFile(path); string(b) != content {
		t.Fatal("file changed")
	}
}

func TestLoadJunkLeavesFileUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	os.WriteFile(path, []byte("junk{"), 0o600)
	if st, err := Load(path); err == nil || st != nil {
		t.Fatalf("%v %v", st, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "junk{" {
		t.Fatal("file changed")
	}
}

func TestLoadMergesDuplicateKeys(t *testing.T) {
	var a, b []string
	for i := 0; i < 8; i++ {
		a = append(a, fmt.Sprintf("[%d,1,%d,1]", base+int64(i), i))
		b = append(b, fmt.Sprintf("[%d,1,%d,1]", base+int64(100+i), 100+i))
	}
	st, err := parse(`{"version":1,"servers":[{"key":"` + HashKey("k") + `","samples":[` + strings.Join(a, ",") + `]},{"key":"` + HashKey("k") + `","samples":[` + strings.Join(b, ",") + `]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	got := st.Samples("k")
	if st.Len() != 1 || len(got) != MaxSamples || got[0].MS != 6 || got[9].MS != 107 {
		t.Fatalf("%d %+v", st.Len(), got)
	}
}

func TestPruneDropsRemovedServers(t *testing.T) {
	st := &Store{}
	for _, k := range []string{"a", "b", "c"} {
		st.Add(k, ok(base, 1))
	}
	if !st.Prune([]string{"a", "c", "zzz"}) || st.Len() != 2 || st.Samples("b") != nil {
		t.Fatal("prune")
	}
	if st.Prune([]string{"a", "c"}) {
		t.Fatal("nothing to prune reported a change")
	}
}

func TestForgetOneServer(t *testing.T) {
	st := &Store{}
	st.Add("a", ok(base, 1))
	st.Add("b", ok(base, 2))
	st.Forget("a")
	st.Forget("missing")
	if st.Len() != 1 || st.Samples("b") == nil {
		t.Fatal("forget")
	}
}

func TestCapSixtyFourServers(t *testing.T) {
	st := &Store{}
	for i := 0; i < MaxServers; i++ {
		if !st.Add(fmt.Sprint("k", i), ok(base, 1)) {
			t.Fatal("refused early")
		}
	}
	if st.Add("extra", ok(base, 1)) || !st.Add("k3", ok(base+1, 2)) {
		t.Fatal("cap")
	}
	var rows []string
	for i := 0; i <= MaxServers; i++ {
		rows = append(rows, fmt.Sprintf(`{"key":"%s","samples":[]}`, HashKey(fmt.Sprint("k", i))))
	}
	if _, err := parse(`{"version":1,"servers":[` + strings.Join(rows, ",") + `]}`); err == nil {
		t.Fatal("65 servers accepted")
	}
}

func TestNoNetworkImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, p := range strings.Fields(string(out)) {
		if p == "net" || strings.HasPrefix(p, "net/") {
			t.Fatalf("history depends on %s", p)
		}
	}
}

func TestLongKeyIsStoredHashed(t *testing.T) {
	// The form allows a 255 byte server and a 2048 byte status URL; with the separator that is 2304 bytes.
	key := strings.Repeat("h", 255) + "\n" + "https://" + strings.Repeat("u", 2040)
	if len(key) < 2300 {
		t.Fatalf("key is only %d bytes", len(key))
	}
	path := filepath.Join(t.TempDir(), FileName)
	st := &Store{}
	if !st.Add(key, ok(base, 9)) {
		t.Fatal("long key refused")
	}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), HashKey(key)) || strings.Contains(string(raw), "hhhh") || strings.Contains(string(raw), "uuuu") || strings.Contains(string(raw), "https") {
		t.Fatalf("file holds address text: %s", raw)
	}
	back, err := Load(path)
	if err != nil || len(back.Samples(key)) != 1 || back.Len() != 1 {
		t.Fatalf("round trip: %v", err)
	}
}

func TestFileHoldsNoAddress(t *testing.T) {
	st := &Store{}
	st.Add("203.0.113.7:36100\nhttps://status.example/x", ok(base, 3))
	b, _ := st.Marshal()
	for _, bad := range []string{"203.0.113", "status.example", "36100", "https"} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("file holds %q: %s", bad, b)
		}
	}
	if len(HashKey("x")) != KeyLen {
		t.Fatal("hash length")
	}
}

func TestSymlinkedHistoryIsRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	body := []byte(`{"version":1,"servers":[]}` + "\n")
	if err := os.WriteFile(target, body, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, FileName)
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if st, err := Load(link); err == nil || st != nil {
		t.Fatalf("Load followed a symlink: %v", err)
	}
	if err := WriteFile(link, body); err == nil {
		t.Fatal("WriteFile replaced a symlink")
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced")
	}
	if b, _ := os.ReadFile(target); string(b) != string(body) {
		t.Fatal("target changed")
	}
}

func TestDirectoryAtHistoryPathIsRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("Load accepted a directory")
	}
}
