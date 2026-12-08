package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// openTest opens a file store on path with a tick the test drives. Each tick
// is reported on the returned channel once it has been handled.
func openTest(t *testing.T, path string) (*fileStore, chan time.Time, chan struct{}) {
	t.Helper()
	tick, ticked := make(chan time.Time), make(chan struct{}, 1)
	f, err := openFile(path, tick, func() { ticked <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, tick, ticked
}

func scorePath(t *testing.T) string {
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		os.Chmod(dir, 0o700)
	}
	return filepath.Join(dir, "scores.json")
}

func writes(f *fileStore) int {
	f.saveMu.Lock()
	defer f.saveMu.Unlock()
	return f.writes
}

// A missing file is created at start, mode 0600, as an empty version 1 file.
func TestFileCreated(t *testing.T) {
	p := scorePath(t)
	f, _, _ := openTest(t, p)
	if f.Name() != "file" || f.Path() != p {
		t.Fatalf("name %q path %q", f.Name(), f.Path())
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
	}
	var doc map[string]any
	b, _ := os.ReadFile(p)
	if err := json.Unmarshal(b, &doc); err != nil || doc["version"] != 1.0 {
		t.Fatalf("new file %s: %v", b, err)
	}
}

// Every board, entry, order, tie, comment and time comes back after a Close and
// a new open, names that are not valid UTF-8 included.
func TestFileRoundTrip(t *testing.T) {
	ctx := context.Background()
	p := scorePath(t)
	f, _, _ := openTest(t, p)
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	odd := "a\xffb"
	puts := []struct {
		k   Key
		asc bool
		e   Entry
	}{
		{Key{"NPWR00002_00", 1}, false, Entry{"alice", 100, []byte("gg"), t0}},
		{Key{"NPWR00002_00", 1}, false, Entry{"bob", 100, nil, t0}}, // exact tie: alice was first
		{Key{"NPWR00002_00", 1}, false, Entry{"carol", -9223372036854775808, []byte{0, 1, 255}, t0.Add(time.Second)}},
		{Key{"NPWR00002_00", 2}, true, Entry{"alice", 61000, nil, t0}},
		{Key{"NPWR00002_00", 2}, true, Entry{odd, 59000, nil, t0}},
		{Key{"T\xfe", 7}, false, Entry{"dave", 9223372036854775807, nil, t0}},
	}
	for _, p := range puts {
		if _, err := f.Put(ctx, p.k, p.asc, p.e); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	g, _, _ := openTest(t, p)
	for _, k := range []Key{{"NPWR00002_00", 1}, {"NPWR00002_00", 2}, {"T\xfe", 7}} {
		wantTotal, want, _ := f.Range(ctx, k, 0, 100)
		total, got, _ := g.Range(ctx, k, 0, 100)
		if total != wantTotal || len(got) != len(want) {
			t.Fatalf("%v: %d entries, want %d", k, total, wantTotal)
		}
		for i := range want {
			w, g := want[i], got[i]
			if w.OnlineID != g.OnlineID || w.Score != g.Score || string(w.Comment) != string(g.Comment) || !w.At.Equal(g.At) {
				t.Errorf("%v rank %d: got %+v, want %+v", k, i+1, g, w)
			}
		}
	}
	// the board order came back too: a better time still ranks first on the lower-is-better board
	if rank, _ := g.Put(ctx, Key{"NPWR00002_00", 2}, false, Entry{"erin", 1, nil, t0}); rank != 1 {
		t.Fatalf("erin's rank %d on the ascending board, want 1", rank)
	}
}

// Writes happen only on a tick with something changed, never on each Put.
func TestFileDebounce(t *testing.T) {
	ctx := context.Background()
	f, tick, ticked := openTest(t, scorePath(t))
	base := writes(f) // the file was created at open
	step := func() { tick <- time.Now(); <-ticked }
	step()
	if n := writes(f); n != base {
		t.Fatalf("a tick with nothing changed wrote %d times", n-base)
	}
	for i := range 100 {
		f.Put(ctx, Key{"T", 1}, false, Entry{OnlineID: "p", Score: int64(i), At: time.Now()})
	}
	if n := writes(f); n != base {
		t.Fatalf("Puts wrote the file %d times before a tick", n-base)
	}
	step()
	if n := writes(f); n != base+1 {
		t.Fatalf("100 Puts and a tick wrote %d times, want 1", n-base)
	}
	// a worse score changes nothing, so nothing is written
	f.Put(ctx, Key{"T", 1}, false, Entry{OnlineID: "p", Score: -1, At: time.Now()})
	step()
	if n := writes(f); n != base+1 {
		t.Fatalf("an unchanged board was written again (%d writes)", n-base)
	}
	f.Put(ctx, Key{"T", 1}, false, Entry{OnlineID: "q", Score: 1, At: time.Now()})
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if n := writes(f); n != base+2 {
		t.Fatalf("Close after a change: %d writes, want 2", n-base)
	}
}

// A failed write leaves the old file whole and no temporary file behind, and
// the next save tries again.
func TestFileAtomicSave(t *testing.T) {
	ctx := context.Background()
	p := scorePath(t)
	f, _, _ := openTest(t, p)
	f.Put(ctx, Key{"T", 1}, false, Entry{OnlineID: "a", Score: 1, At: time.Now()})
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	f.Put(ctx, Key{"T", 1}, false, Entry{OnlineID: "b", Score: 2, At: time.Now()})
	boom := errors.New("power cut")
	var tmpSeen string
	f.beforeRename = func(tmp string) error { tmpSeen = tmp; return boom }
	if err := f.Save(); !errors.Is(err, boom) {
		t.Fatalf("save: %v", err)
	}
	after, _ := os.ReadFile(p)
	if string(after) != string(before) {
		t.Fatal("a failed save changed the file")
	}
	if _, err := os.Stat(tmpSeen); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file %s left behind: %v", tmpSeen, err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("folder holds %d files, want only the score file", len(ents))
	}
	f.beforeRename = nil
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	g, _, _ := openTest(t, p)
	if total, _, _ := g.Range(ctx, Key{"T", 1}, 0, 10); total != 2 {
		t.Fatalf("after the retry the file has %d entries, want 2", total)
	}

	// A reader never sees a part of a file while saves run. Windows refuses a rename over a file that is open for
	// reading, so there a save during a read fails (and is retried on the next tick, as above): this part is Unix only.
	if runtime.GOOS == "windows" {
		return
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(p)
			var doc fileDoc
			if err != nil || json.Unmarshal(b, &doc) != nil {
				t.Errorf("read a broken file (%d bytes): %v", len(b), err)
				return
			}
		}
	}()
	for i := range 50 {
		f.Put(ctx, Key{"T", 2}, false, Entry{OnlineID: "x", Score: int64(i), Comment: []byte(strings.Repeat("c", 64)), At: time.Now()})
		if err := f.Save(); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

// A leftover temporary file from a crash is removed at open; other files are not.
func TestFileLeftoverRemoved(t *testing.T) {
	p := scorePath(t)
	dir := filepath.Dir(p)
	left := filepath.Join(dir, ".scores.json.tmp-123")
	other := filepath.Join(dir, "notes.txt")
	os.WriteFile(left, []byte("{"), 0o600)
	os.WriteFile(other, []byte("keep"), 0o600)
	openTest(t, p)
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("leftover not removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("another file was removed: %v", err)
	}
}

// A file that is not a valid score file stops the open, and stays as it was.
func TestFileCorruptRefused(t *testing.T) {
	entry := `{"id":"a","score":1,"at":"2026-01-02T03:04:05Z"}`
	board := func(entries string) string {
		return `{"version":1,"boards":[{"title":"T","board":1,"ascending":false,"entries":[` + entries + `]}]}`
	}
	cases := map[string]string{
		"not json":       "{\"version\":1,\"boards\":[",
		"empty":          "",
		"wrong version":  `{"version":2,"boards":[]}`,
		"no version":     `{"boards":[]}`,
		"unknown field":  `{"version":1,"boards":[],"extra":true}`,
		"trailing data":  `{"version":1,"boards":[]} {}`,
		"duplicate id":   board(entry + "," + entry),
		"long id":        board(`{"id":"abcdefghijklmnopq","score":1,"at":"2026-01-02T03:04:05Z"}`),
		"no id":          board(`{"score":1,"at":"2026-01-02T03:04:05Z"}`),
		"both ids":       board(`{"id":"a","id_b64":"YQ==","score":1,"at":"2026-01-02T03:04:05Z"}`),
		"long comment":   board(`{"id":"a","score":1,"comment":"` + strings.Repeat("A", 88) + `","at":"2026-01-02T03:04:05Z"}`),
		"bad score":      board(`{"id":"a","score":1.5,"at":"2026-01-02T03:04:05Z"}`),
		"score overflow": board(`{"id":"a","score":9223372036854775808,"at":"2026-01-02T03:04:05Z"}`),
		"empty board":    board(""),
		"duplicate board": `{"version":1,"boards":[{"title":"T","board":1,"entries":[` + entry + `]},` +
			`{"title":"T","board":1,"entries":[` + entry + `]}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			p := scorePath(t)
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := openFile(p, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "is not usable") || !strings.Contains(err.Error(), p) {
				t.Fatalf("got %v", err)
			}
			if b, _ := os.ReadFile(p); string(b) != body {
				t.Fatal("the refused file was changed")
			}
		})
	}
}

func TestFileTooLargeRefused(t *testing.T) {
	p := scorePath(t)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, maxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := openFile(p, nil, nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("got %v", err)
	}
}

func TestFilePathRefused(t *testing.T) {
	for _, p := range []string{"", "scores.json", "./scores.json"} {
		if _, err := Open("file:" + p); err == nil || !strings.Contains(err.Error(), "absolute path") {
			t.Errorf("file:%s: %v", p, err)
		}
	}
	if _, err := Open("file:" + filepath.Join(t.TempDir(), "missing", "scores.json")); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Errorf("missing folder: %v", err)
	}
	dir := t.TempDir()
	if _, err := Open("file:" + dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a folder as the file: %v", err)
	}
	// the case of the path is kept, while the scheme may be any case
	p := filepath.Join(scorePathDir(t), "Scores.JSON")
	st, err := Open(" FILE:" + p + "\n")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.(Persistent).Path() != p {
		t.Fatalf("path %q, want %q", st.(Persistent).Path(), p)
	}
}

func scorePathDir(t *testing.T) string { return filepath.Dir(scorePath(t)) }

// The file backend caps the players across all boards, so the file stays
// within maxFileBytes; the worst case of every entry fits.
func TestFileWorstCaseFits(t *testing.T) {
	id := strings.Repeat("\x01", maxIDBytes) // valid UTF-8 that JSON escapes as \u0001: the longest form
	title := strings.Repeat("\x01", maxTitleBytes)
	fb := fileBoard{Board: 4294967295, Ascending: true, Entries: []fileEntry{{Score: -9223372036854775808,
		Comment: make([]byte, maxComment), At: time.Date(2026, 12, 31, 23, 59, 59, 999999999, time.FixedZone("", -12*3600))}}}
	fb.Title, _ = name(title)
	fb.Entries[0].ID, _ = name(id)
	one, err := json.Marshal(fb)
	if err != nil {
		t.Fatal(err)
	}
	// every entry on a board of its own is the largest a file can be
	if worst := (len(one) + 1) * maxFileEntries; worst+100 > maxFileBytes {
		t.Fatalf("worst case %d bytes is over the %d byte cap", worst, maxFileBytes)
	}
}

func TestFileEntryLimit(t *testing.T) {
	ctx := context.Background()
	f, _, _ := openTest(t, scorePath(t))
	f.maxEntries = 3
	for i, who := range []string{"a", "b", "c"} {
		if _, err := f.Put(ctx, Key{"T", uint32(i)}, false, Entry{OnlineID: who, Score: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Put(ctx, Key{"T", 9}, false, Entry{OnlineID: "d", Score: 1}); !errors.Is(err, ErrFull) {
		t.Fatalf("fourth player: %v, want ErrFull", err)
	}
	// a player already on a board can still improve
	if _, err := f.Put(ctx, Key{"T", 0}, false, Entry{OnlineID: "a", Score: 5}); err != nil {
		t.Fatalf("update at the limit: %v", err)
	}
	if NewMemory().(*memory).maxEntries != 0 || f.maxEntries == 0 {
		t.Fatal("only the file backend has a total limit")
	}
}

// A save that fails in the background is reported and tried again.
func TestFileSaveErrorReported(t *testing.T) {
	f, tick, ticked := openTest(t, scorePath(t))
	var got []error
	var mu sync.Mutex
	f.OnSaveError(func(err error) { mu.Lock(); got = append(got, err); mu.Unlock() })
	f.Put(context.Background(), Key{"T", 1}, false, Entry{OnlineID: "a", Score: 1})
	f.beforeRename = func(string) error { return errors.New("disk full") }
	tick <- time.Now()
	<-ticked
	f.beforeRename = nil
	tick <- time.Now()
	<-ticked
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || !strings.Contains(got[0].Error(), "disk full") {
		t.Fatalf("reported %v", got)
	}
}
