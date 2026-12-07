package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// SaveEvery is how often the file backend writes its boards when a score
// changed since the last write. A crash loses at most this much; a clean stop
// loses nothing, because Close writes once more. 30 seconds keeps a full
// rewrite of even the largest file (maxFileBytes) rare, while a crash costs a
// player at most one or two runs.
const SaveEvery = 30 * time.Second

// The file backend's own limits, on top of the memory backend's. Every board
// in the file is rewritten on each save, so the total is bounded: at most
// maxFileEntries players across all boards, and a file no larger than
// maxFileBytes (the worst case of maxFileEntries entries fits in it;
// TestFileWorstCaseFits checks).
const (
	maxFileEntries = 100000
	maxFileBytes   = 64 << 20
	fileVersion    = 1
	maxTitleBytes  = 12 // the communication ID a HELLO carries
	maxIDBytes     = 16 // an online ID
	maxComment     = 64
)

// Persistent is a Store that keeps its boards in a file between runs.
type Persistent interface {
	Store
	// Path is the file the boards are kept in.
	Path() string
	// OnSaveError sets what a failed background save calls. A failed save
	// keeps the old file and is tried again at the next interval.
	OnSaveError(func(error))
}

// fileStore is the memory backend with its boards written to a file: read at
// start, written at most every SaveEvery when something changed, and once
// more by Close.
type fileStore struct {
	*memory
	path string

	saveMu sync.Mutex // one write at a time
	saved  uint64     // memory.changes at the last write, under saveMu
	writes int        // files written, under saveMu (for tests)

	errMu sync.Mutex
	onErr func(error)

	// beforeRename, when set (tests only), runs after the temporary file is
	// written and synced and before it replaces the file.
	beforeRename func(tmp string) error

	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// fileDoc is the file's JSON. Entries are in rank order. A title or online ID
// that is not valid UTF-8 is kept in its _b64 field instead, so any name a
// client sent survives the round trip.
type fileDoc struct {
	Version int         `json:"version"`
	Saved   time.Time   `json:"saved"`
	Boards  []fileBoard `json:"boards"`
}

type fileBoard struct {
	Title     *string     `json:"title,omitempty"`
	TitleB64  []byte      `json:"title_b64,omitempty"`
	Board     uint32      `json:"board"`
	Ascending bool        `json:"ascending"`
	Entries   []fileEntry `json:"entries"`
}

type fileEntry struct {
	ID      *string   `json:"id,omitempty"`
	IDB64   []byte    `json:"id_b64,omitempty"`
	Score   int64     `json:"score"`
	Comment []byte    `json:"comment,omitempty"`
	At      time.Time `json:"at"`
}

// OpenFile opens the file backend on path, which must be absolute. A missing
// file is created (mode 0600); an existing one is loaded, and one that is not
// a valid score file is refused, never overwritten, and so is a symbolic
// link at path. On systems with Unix permissions the file and its folder must
// not be writable by group or others.
func OpenFile(path string) (Persistent, error) {
	f, err := openFile(path, nil, nil)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// openFile is OpenFile with the save tick given (nil: every SaveEvery), and
// afterTick, when set, called after each tick is handled (tests).
func openFile(path string, tick <-chan time.Time, afterTick func()) (*fileStore, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, errors.New("file: needs an absolute path, for example file:/var/lib/psnr/scores.json")
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	di, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("score file folder %s: %w", dir, unwrapPath(err))
	}
	if !di.IsDir() {
		return nil, fmt.Errorf("score file folder %s is not a folder", dir)
	}
	if groupWritable(di) {
		return nil, fmt.Errorf("score file folder %s can be written by group or others: chmod go-w it", dir)
	}
	f := &fileStore{memory: NewMemory().(*memory), path: path, stop: make(chan struct{}), done: make(chan struct{})}
	f.maxEntries = maxFileEntries
	// Lstat, not Stat: a save renames a new file over path, which would
	// replace a symbolic link with a regular file and leave its target stale.
	fi, err := os.Lstat(path)
	switch {
	case err == nil && fi.Mode()&os.ModeSymlink != 0:
		return nil, fmt.Errorf("score file %s is a symbolic link: set the real file's path instead", path)
	case errors.Is(err, os.ErrNotExist):
		if err := f.write(&fileDoc{Version: fileVersion, Saved: time.Now().UTC(), Boards: []fileBoard{}}); err != nil {
			return nil, fmt.Errorf("could not create the score file %s: %w", path, err)
		}
	case err != nil:
		return nil, fmt.Errorf("score file %s: %w", path, unwrapPath(err))
	default:
		if err := f.load(fi); err != nil {
			return nil, err
		}
	}
	removeLeftovers(path)
	var t *time.Ticker
	if tick == nil {
		t = time.NewTicker(SaveEvery)
		tick = t.C
	}
	go func() {
		defer close(f.done)
		if t != nil {
			defer t.Stop()
		}
		for {
			select {
			case <-tick:
				if err := f.Save(); err != nil {
					f.report(err)
				}
				if afterTick != nil {
					afterTick()
				}
			case <-f.stop:
				return
			}
		}
	}()
	return f, nil
}

func unwrapPath(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// groupWritable reports whether group or others may write fi. Windows has
// no such bits, so it is never refused there.
func groupWritable(fi os.FileInfo) bool {
	return runtime.GOOS != "windows" && fi.Mode().Perm()&0o022 != 0
}

// load reads the file at start. Any fault refuses the start: the file is
// left as it is, so nothing in it is lost by a restart.
func (f *fileStore) load(fi os.FileInfo) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("score file %s is not usable: "+format+"; fix it or move it away (the server does not overwrite it)", append([]any{f.path}, a...)...)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("score file %s is not a regular file", f.path)
	}
	if groupWritable(fi) {
		return fmt.Errorf("score file %s can be written by group or others: chmod 600 it", f.path)
	}
	if fi.Size() > maxFileBytes {
		return bad("larger than %d bytes", maxFileBytes)
	}
	r, err := os.Open(f.path)
	if err != nil {
		return fmt.Errorf("score file %s: %w", f.path, unwrapPath(err))
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return fmt.Errorf("score file %s: %w", f.path, err)
	}
	if len(b) > maxFileBytes {
		return bad("larger than %d bytes", maxFileBytes)
	}
	var doc fileDoc
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return bad("%v", err)
	}
	if dec.More() {
		return bad("data after the end of the JSON")
	}
	if doc.Version != fileVersion {
		return bad("version %d, this server reads version %d", doc.Version, fileVersion)
	}
	m := f.memory
	for i, fb := range doc.Boards {
		title, err := pick(fb.Title, fb.TitleB64, maxTitleBytes)
		if err != nil {
			return bad("board %d: title: %v", i, err)
		}
		k := Key{Title: title, Board: fb.Board}
		if m.boards[k] != nil {
			return bad("board %d: title %q board %d appears twice", i, title, fb.Board)
		}
		if len(fb.Entries) == 0 {
			return bad("board %d: no entries", i)
		}
		if len(fb.Entries) > m.maxEntriesPerBoard {
			return bad("board %d: more than %d entries", i, m.maxEntriesPerBoard)
		}
		if m.titles[title] >= m.maxBoardsPerTitle {
			return bad("title %q: more than %d boards", title, m.maxBoardsPerTitle)
		}
		if m.titles[title] == 0 && len(m.titles) >= m.maxTitles {
			return bad("more than %d titles", m.maxTitles)
		}
		if m.entries+len(fb.Entries) > m.maxEntries {
			return bad("more than %d entries in all", m.maxEntries)
		}
		bd := &board{ascending: fb.Ascending, entries: make(map[string]*Entry, len(fb.Entries)), order: make([]*Entry, 0, len(fb.Entries))}
		for j, fe := range fb.Entries {
			id, err := pick(fe.ID, fe.IDB64, maxIDBytes)
			if err != nil {
				return bad("board %d entry %d: id: %v", i, j, err)
			}
			if bd.entries[id] != nil {
				return bad("board %d: player %q appears twice", i, id)
			}
			if len(fe.Comment) > maxComment {
				return bad("board %d entry %d: comment longer than %d bytes", i, j, maxComment)
			}
			bd.add(&Entry{OnlineID: id, Score: fe.Score, Comment: fe.Comment, At: fe.At})
		}
		m.boards[k] = bd
		m.titles[title]++
		m.entries += len(fb.Entries)
	}
	return nil
}

// pick returns the name from its plain or _b64 field: exactly one is set.
func pick(plain *string, raw []byte, max int) (string, error) {
	var s string
	switch {
	case plain != nil && raw != nil:
		return "", errors.New("both the plain and the _b64 field are set")
	case plain != nil:
		s = *plain
	case raw != nil:
		s = string(raw)
	default:
		return "", errors.New("missing")
	}
	if len(s) > max {
		return "", fmt.Errorf("longer than %d bytes", max)
	}
	return s, nil
}

// name is the inverse of pick.
func name(s string) (*string, []byte) {
	if utf8.ValidString(s) {
		return &s, nil
	}
	return nil, []byte(s)
}

// Path is the file the boards are kept in.
func (f *fileStore) Path() string { return f.path }

func (f *fileStore) Name() string { return "file" }

func (f *fileStore) OnSaveError(fn func(error)) {
	f.errMu.Lock()
	f.onErr = fn
	f.errMu.Unlock()
}

func (f *fileStore) report(err error) {
	f.errMu.Lock()
	fn := f.onErr
	f.errMu.Unlock()
	if fn != nil {
		fn(err)
	}
}

// Save writes the boards to the file if a score changed since the last
// write. The boards are copied under the store's lock and written outside it,
// so requests wait only for the copy.
func (f *fileStore) Save() error {
	f.saveMu.Lock()
	defer f.saveMu.Unlock()
	m := f.memory
	m.mu.Lock()
	gen := m.changes
	if gen == f.saved {
		m.mu.Unlock()
		return nil
	}
	doc := &fileDoc{Version: fileVersion, Boards: make([]fileBoard, 0, len(m.boards))}
	for k, b := range m.boards {
		fb := fileBoard{Board: k.Board, Ascending: b.ascending, Entries: make([]fileEntry, len(b.order))}
		fb.Title, fb.TitleB64 = name(k.Title)
		for i, e := range b.order {
			fe := fileEntry{Score: e.Score, Comment: e.Comment, At: e.At}
			fe.ID, fe.IDB64 = name(e.OnlineID)
			fb.Entries[i] = fe
		}
		doc.Boards = append(doc.Boards, fb)
	}
	m.mu.Unlock()
	doc.Saved = time.Now().UTC()
	if err := f.write(doc); err != nil {
		return fmt.Errorf("score file %s: %w", f.path, err)
	}
	f.saved = gen
	return nil
}

// write replaces the file with doc: a temporary file in the same folder is
// written, synced and renamed over it, so a crash at any point leaves either
// the old file or the new one, never a part of one.
func (f *fileStore) write(doc *fileDoc) error {
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if len(b) > maxFileBytes {
		return fmt.Errorf("the boards need %d bytes, more than the %d a score file may hold", len(b), maxFileBytes)
	}
	dir := filepath.Dir(f.path)
	tmp, err := os.CreateTemp(dir, tempPrefix(f.path)+"*") // mode 0600
	if err != nil {
		return unwrapPath(err)
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if f.beforeRename != nil {
		if err := f.beforeRename(tmpName); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, f.path); err != nil {
		return unwrapPath(err)
	}
	ok = true
	f.writes++
	syncDir(dir)
	return nil
}

// tempPrefix names the temporary files of path: hidden, next to it.
func tempPrefix(path string) string { return "." + filepath.Base(path) + ".tmp-" }

// removeLeftovers deletes temporary files a crash in the middle of a write
// left behind. Only regular files with the names this backend makes are
// touched.
func removeLeftovers(path string) {
	dir, prefix := filepath.Dir(path), tempPrefix(path)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// syncDir makes the rename itself durable. Windows cannot open a folder for
// that, and its rename needs no extra step.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// Close stops the background writes and writes the boards one last time if
// anything changed.
func (f *fileStore) Close() error {
	f.closeOnce.Do(func() {
		close(f.stop)
		<-f.done
		f.closeErr = f.Save()
	})
	return f.closeErr
}
