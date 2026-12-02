// Package history keeps the last few Check results of each saved server on this computer: when, reachable or not, the
// round trip and the room count. The file is a small JSON file beside servers.json. Nothing in this package touches the
// network, and nothing in it is ever sent anywhere.
package history

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// FileName is the history file's name, in the same folder as servers.json.
const FileName = "check-history.json"

const (
	// Version is the file format version.
	Version = 1
	// MaxSamples is the most results kept for one server; the oldest are dropped.
	MaxSamples = 10
	// MaxServers is the most servers the file holds (the same as the saved list).
	MaxServers = 64
	// MaxFileBytes is the largest history file the app reads or writes.
	MaxFileBytes = 64 << 10
	// KeyLen is the length of a stored key: the lowercase hex SHA-256 of the server key, so the file never holds an
	// address or status URL and a key is always the same short size.
	KeyLen = 64
	// MaxMS is the largest round trip stored, in milliseconds.
	MaxMS = 60000
	// MaxRooms is the largest room count stored.
	MaxRooms = 200
)

// Status values of a sample. An unchecked server has no sample at all.
const (
	Unavailable = 0
	Reachable   = 1
)

// NoRooms is the room count of a check that did not read a room list.
const NoRooms = -1

// ErrNewer means the file was made by a newer app. It is left untouched and history stays off.
var ErrNewer = errors.New("check history was made by a newer app")

// Sample is one finished Check. MS is 0 unless the server was reachable.
type Sample struct {
	Time   int64 // Unix seconds
	Status int
	MS     int
	Rooms  int
}

func (s Sample) valid(now time.Time) bool {
	return s.Time >= minTime && s.Time <= now.Add(24*time.Hour).Unix() &&
		(s.Status == Unavailable || s.Status == Reachable) &&
		s.MS >= 0 && s.MS <= MaxMS && (s.Status == Reachable || s.MS == 0) &&
		s.Rooms >= NoRooms && s.Rooms <= MaxRooms
}

// minTime is 2020-01-01 UTC.
var minTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

type serverSamples struct {
	key     string // HashKey of the caller's key
	samples []Sample
}

// Store is the history of all servers, in the order each was first seen. Samples stay in the order they were added.
// Callers pass their own key (any non-empty text); the store files it under HashKey.
type Store struct {
	servers []serverSamples
}

// HashKey is the name a server key has in the file: its lowercase hex SHA-256.
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func validHash(h string) bool {
	if len(h) != KeyLen {
		return false
	}
	for i := 0; i < len(h); i++ {
		if c := h[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

type fileEntry struct {
	Key     string            `json:"key"`
	Samples []json.RawMessage `json:"samples"`
}

type fileFormat struct {
	Version int         `json:"version"`
	Servers []fileEntry `json:"servers"`
}

// index finds a server by its hashed key.
func (st *Store) index(hashed string) int {
	for i, s := range st.servers {
		if s.key == hashed {
			return i
		}
	}
	return -1
}

// Add appends a sample for key and drops the oldest beyond MaxSamples. It reports false, and adds nothing, for a bad
// key or sample or when MaxServers servers are already held.
func (st *Store) Add(key string, s Sample) bool {
	if key == "" || !s.valid(time.Now()) {
		return false
	}
	h := HashKey(key)
	i := st.index(h)
	if i < 0 {
		if len(st.servers) >= MaxServers {
			return false
		}
		st.servers = append(st.servers, serverSamples{key: h})
		i = len(st.servers) - 1
	}
	st.servers[i].samples = trim(append(st.servers[i].samples, s))
	return true
}

func trim(s []Sample) []Sample {
	if len(s) > MaxSamples {
		s = append([]Sample(nil), s[len(s)-MaxSamples:]...)
	}
	return s
}

// Samples returns a copy of the samples of key, oldest first.
func (st *Store) Samples(key string) []Sample {
	if i := st.index(HashKey(key)); i >= 0 {
		return append([]Sample(nil), st.servers[i].samples...)
	}
	return nil
}

// Forget deletes the history of one server.
func (st *Store) Forget(key string) {
	if i := st.index(HashKey(key)); i >= 0 {
		st.servers = append(st.servers[:i:i], st.servers[i+1:]...)
	}
}

// Prune deletes the history of every server not in live and reports whether anything was deleted.
func (st *Store) Prune(live []string) bool {
	keep := make(map[string]bool, len(live))
	for _, k := range live {
		keep[HashKey(k)] = true
	}
	var next []serverSamples
	for _, s := range st.servers {
		if keep[s.key] {
			next = append(next, s)
		}
	}
	changed := len(next) != len(st.servers)
	st.servers = next
	return changed
}

// Len is the number of servers with history.
func (st *Store) Len() int { return len(st.servers) }

// Summary is what the samples of one server say. With no samples every field is zero.
type Summary struct {
	Count     int // samples held
	Reachable int // of those, reachable
	BestMS    int // smallest round trip among reachable samples; 0 when none
	WorstMS   int
}

// Summary computes the summary of key from its stored samples.
func (st *Store) Summary(key string) Summary {
	var sum Summary
	for _, s := range st.Samples(key) {
		sum.Count++
		if s.Status != Reachable {
			continue
		}
		if sum.Reachable == 0 || s.MS < sum.BestMS {
			sum.BestMS = s.MS
		}
		if s.MS > sum.WorstMS {
			sum.WorstMS = s.MS
		}
		sum.Reachable++
	}
	return sum
}

// Parse reads a store from r. Unknown fields, extra data, too many servers and a file over MaxFileBytes are errors; a
// newer version gives ErrNewer. A bad sample or a key that is not 64 lowercase hex digits is dropped alone, and duplicate keys are merged.
func Parse(r io.Reader) (*Store, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("the check history is larger than %d KiB", MaxFileBytes>>10)
	}
	// A newer file may have fields this app does not know, so the version is read before the strict pass.
	var peek struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &peek) == nil && peek.Version > Version {
		return nil, ErrNewer
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f fileFormat
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("the check history is not valid: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the check history has data after its end")
	}
	if f.Version != Version {
		return nil, fmt.Errorf("the check history has version %d; this app reads version %d", f.Version, Version)
	}
	if len(f.Servers) > MaxServers {
		return nil, fmt.Errorf("the check history holds more than %d servers", MaxServers)
	}
	st := &Store{}
	now := time.Now()
	for _, e := range f.Servers {
		if !validHash(e.Key) {
			continue
		}
		i := st.index(e.Key)
		if i < 0 {
			st.servers = append(st.servers, serverSamples{key: e.Key})
			i = len(st.servers) - 1
		}
		for _, raw := range e.Samples {
			var row []int64
			if json.Unmarshal(raw, &row) != nil || len(row) != 4 {
				continue
			}
			s := Sample{Time: row[0], Status: clamp(row[1]), MS: clamp(row[2]), Rooms: clamp(row[3])}
			if s.Status != int(row[1]) || s.MS != int(row[2]) || s.Rooms != int(row[3]) || !s.valid(now) {
				continue
			}
			st.servers[i].samples = append(st.servers[i].samples, s)
		}
		st.servers[i].samples = trim(st.servers[i].samples)
	}
	return st, nil
}

// clamp narrows a number to int without wrapping; an out-of-range number becomes one valid() refuses.
func clamp(v int64) int {
	if v > 1<<31 {
		return 1 << 31
	}
	if v < -(1 << 31) {
		return -(1 << 31)
	}
	return int(v)
}

// Marshal renders the store in the file format, with a final newline.
func (st *Store) Marshal() ([]byte, error) {
	type out struct {
		Key     string     `json:"key"`
		Samples [][4]int64 `json:"samples"`
	}
	f := struct {
		Version int   `json:"version"`
		Servers []out `json:"servers"`
	}{Version: Version, Servers: []out{}}
	for _, s := range st.servers {
		o := out{Key: s.key, Samples: [][4]int64{}}
		for _, x := range s.samples {
			o.Samples = append(o.Samples, [4]int64{x.Time, int64(x.Status), int64(x.MS), int64(x.Rooms)})
		}
		f.Servers = append(f.Servers, o)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// PathFor returns where the history lives for a settings file path: beside it.
func PathFor(settingsPath string) string { return filepath.Join(filepath.Dir(settingsPath), FileName) }

// Load reads the store at path. A missing file is an empty store. Any other error, including ErrNewer, leaves the file
// as it is and gives no store.
func Load(path string) (*Store, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Store{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: the check history is not a regular file", path)
	}
	fh, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Store{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := Parse(fh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return st, nil
}

// Save writes the store to path atomically: a temporary file in the same folder, mode 0600, synced, then a rename over
// the old file. It creates the folder (0700).
func Save(path string, st *Store) error {
	b, err := st.Marshal()
	if err != nil {
		return err
	}
	return WriteFile(path, b)
}

// WriteFile writes data made by Marshal to path the way Save does. It lets a caller render the store under its own lock
// and do the slow disk write outside it.
func WriteFile(path string, b []byte) error {
	if len(b) > MaxFileBytes {
		return fmt.Errorf("the check history is larger than %d KiB", MaxFileBytes>>10)
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("check history: %s is not a regular file", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("check history: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+FileName+".*")
	if err != nil {
		return fmt.Errorf("check history: %w", err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly after the rename
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("check history %s: %w", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("check history: %w", err)
	}
	return nil
}
