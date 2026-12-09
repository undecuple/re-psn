package games

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode"
	"unicode/utf8"
)

// LastFileName is the file, beside the game list, that remembers for each title communication ID which saved game the
// player last started with Play. It is only a hint for which game the join-link panel chooses first; it never starts
// anything, and it holds no program, argument or confirmation.
const LastFileName = "games-last.json"

// lastVersion is the version of the last-used file format.
const lastVersion = 1

// maxLastBytes is the largest last-used file the app reads: MaxEntries records of the longest title and name fit.
const maxLastBytes = 32 << 10

// LastUsed maps a title communication ID to the name of the saved game last started for it.
type LastUsed map[string]string

type lastFormat struct {
	Version int               `json:"version"`
	Titles  map[string]string `json:"last_used"`
}

// LastPathFor returns where the last-used file lives for a settings file path: beside it, like the game list.
func LastPathFor(settingsPath string) string {
	return filepath.Join(filepath.Dir(settingsPath), LastFileName)
}

// validTitle reports a title communication ID in the form Normalize and Validate leave: 1 to MaxTitleIDBytes upper-case
// letters, digits, - and _.
func validTitle(t string) bool {
	if t == "" || len(t) > MaxTitleIDBytes {
		return false
	}
	for _, r := range t {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// validName reports a game name Validate would accept.
func validName(n string) bool {
	if c := utf8.RuneCountInString(n); c < 1 || c > MaxNameRunes || !utf8.ValidString(n) {
		return false
	}
	for _, r := range n {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

// ParseLastUsed reads a last-used file: version 1, known fields only, at most MaxEntries records of a valid title ID and
// game name, at most maxLastBytes bytes, and nothing after the JSON value. A record may name a game that is no longer in
// the list; For and Record skip it.
func ParseLastUsed(r io.Reader) (LastUsed, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxLastBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxLastBytes {
		return nil, fmt.Errorf("the last-used file is larger than %d KiB", maxLastBytes>>10)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f lastFormat
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("the last-used file is not valid: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the last-used file has data after its end")
	}
	if f.Version != lastVersion {
		return nil, fmt.Errorf("the last-used file has version %d; this app reads version %d", f.Version, lastVersion)
	}
	if len(f.Titles) > MaxEntries {
		return nil, fmt.Errorf("the last-used file holds more than %d titles", MaxEntries)
	}
	u := LastUsed{}
	for t, n := range f.Titles {
		if !validTitle(t) || !validName(n) {
			return nil, errors.New("the last-used file has an invalid title ID or game name")
		}
		u[t] = n
	}
	return u, nil
}

// LoadLastUsed reads the last-used file at path. A missing file is an empty record.
func LoadLastUsed(path string) (LastUsed, error) {
	fh, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return LastUsed{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	u, err := ParseLastUsed(fh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return u, nil
}

// SaveLastUsed writes the record to path the way Save writes the game list: mode 0600, by atomic replacement.
func SaveLastUsed(path string, u LastUsed) error {
	titles := map[string]string(u)
	if titles == nil {
		titles = map[string]string{}
	}
	b, err := json.MarshalIndent(lastFormat{Version: lastVersion, Titles: titles}, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(b, '\n'), "last-used file")
}

// playable reports whether l holds a game with this name, this title ID and a program: one the join-link panel can offer.
func playable(l *List, title, name string) bool {
	i := l.Index(name)
	return i >= 0 && l.Entries[i].TitleID == title && l.Entries[i].Program != ""
}

// For returns the name of the game last started for title, or "" when there is none or the record no longer fits l: that
// game was removed or renamed, has another title ID now, or no program.
func (u LastUsed) For(l *List, title string) string {
	if n, ok := u[title]; ok && playable(l, title, n) {
		return n
	}
	return ""
}

// Current is the records that still fit l (see For).
func (u LastUsed) Current(l *List) LastUsed {
	out := LastUsed{}
	for t := range u {
		if n := u.For(l, t); n != "" {
			out[t] = n
		}
	}
	return out
}

// Record returns the records that still fit l with name as the game last started for title, when that game fits too.
// Records that no longer fit are dropped, so the file never holds more titles than the list has games.
func (u LastUsed) Record(l *List, title, name string) LastUsed {
	out := u.Current(l)
	if playable(l, title, name) {
		out[title] = name
	}
	return out
}
