// Package games keeps the user's own list of games: the name the player gives each one, the saved server it plays on, and
// optionally the online ID to use there and the title communication ID. The list is a small JSON file beside the settings
// file. It holds no keys and no tokens, nothing in this package touches the network, and the app launches no game.
package games

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/undecuple/re-psn/app/internal/config"
	"github.com/undecuple/re-psn/app/internal/servers"
)

// FileName is the list's name, in the same folder as the settings file.
const FileName = "games.json"

const (
	// Version is the file format version that supports a title communication ID. It is written only while some entry has
	// one, so a list without title IDs stays readable by app builds that know only version 1.
	Version             = 2
	versionWithoutTitle = 1
	// MaxTitleIDBytes is the longest title communication ID.
	MaxTitleIDBytes = 12
	// MaxEntries is the most games a list may hold.
	MaxEntries = 64
	// MaxFileBytes is the largest list file the app reads.
	MaxFileBytes = 64 << 10
	// MaxNameRunes is the longest game name.
	MaxNameRunes = 64
)

// Entry is one game. Server and StatusURL are the key of a saved server (see servers.Key), not a copy of its other fields.
// PlayerName may be empty: the game then uses the name in the app's settings.
type Entry struct {
	Name       string `json:"name"`
	Server     string `json:"server"`
	StatusURL  string `json:"status_url,omitempty"`
	PlayerName string `json:"player_name,omitempty"`
	TitleID    string `json:"title_id,omitempty"`
}

// List is the user's games, in the order they were added.
type List struct {
	Entries []Entry
}

type fileFormat struct {
	Version int     `json:"version"`
	Games   []Entry `json:"games"`
}

// PlainServer reports whether a game server address is only letters, digits, dots, dashes, colons and square brackets, so it can
// be shown in a command line for the user to paste without any quoting. The saved-servers list accepts more than this; the page
// shows no line for such a server, and a game cannot be added for it.
func PlainServer(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == ':' || r == '[' || r == ']' || r == '_') {
			return false
		}
	}
	return true
}

// ServerKey is the key of the saved server this game uses.
func ServerKey(e Entry) string {
	return servers.Key(servers.Entry{Server: e.Server, StatusURL: e.StatusURL})
}

// Normalize puts an entry in its one canonical form: spaces trimmed, the server pair as servers.Normalize writes it, and
// the title communication ID in upper case, as servers report it (only ASCII letters change, so no other character can
// become a valid one).
func Normalize(e Entry) Entry {
	s := servers.Normalize(servers.Entry{Server: e.Server, StatusURL: e.StatusURL})
	e.Name = strings.TrimSpace(e.Name)
	e.Server, e.StatusURL = s.Server, s.StatusURL
	e.PlayerName = strings.TrimSpace(e.PlayerName)
	e.TitleID = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, strings.TrimSpace(e.TitleID))
	return e
}

// Validate reports whether e is acceptable as it is; Normalize it first.
func Validate(e Entry) error {
	if e != Normalize(e) {
		return errors.New("the game entry is not in its normal form")
	}
	if n := utf8.RuneCountInString(e.Name); n < 1 || n > MaxNameRunes {
		return fmt.Errorf("the game name must be 1 to %d characters", MaxNameRunes)
	}
	if !utf8.ValidString(e.Name) {
		return errors.New("the game name is not valid text")
	}
	for _, r := range e.Name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return errors.New("the game name has a control or text-direction character")
		}
	}
	if err := servers.Validate(servers.Entry{Name: "x", Server: e.Server, StatusURL: e.StatusURL}); err != nil {
		return err
	}
	if !PlainServer(e.Server) {
		return errors.New("a game's server must be a plain host name or address and a port: letters, digits, dots, dashes, colons and square brackets only")
	}
	if e.PlayerName != "" {
		if err := config.ValidateName(e.PlayerName); err != nil {
			return err
		}
	}
	if len(e.TitleID) > MaxTitleIDBytes {
		return fmt.Errorf("the title communication ID must be at most %d characters, such as NPWR00860_00", MaxTitleIDBytes)
	}
	for _, r := range e.TitleID {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return errors.New("the title communication ID may hold only letters, digits, - and _")
		}
	}
	return nil
}

// Index returns the position of the game with this name, or -1.
func (l *List) Index(name string) int {
	for i, e := range l.Entries {
		if e.Name == name {
			return i
		}
	}
	return -1
}

// Add appends e after normalizing and validating it. A duplicate name or a full list is an error.
func (l *List) Add(e Entry) error {
	e = Normalize(e)
	if err := Validate(e); err != nil {
		return err
	}
	if len(l.Entries) >= MaxEntries {
		return fmt.Errorf("the list already holds %d games", MaxEntries)
	}
	if l.Index(e.Name) >= 0 {
		return errors.New("a game with that name is already in the list")
	}
	l.Entries = append(l.Entries, e)
	return nil
}

// Remove deletes the game with this name and reports whether there was one.
func (l *List) Remove(name string) bool {
	i := l.Index(strings.TrimSpace(name))
	if i < 0 {
		return false
	}
	l.Entries = append(l.Entries[:i:i], l.Entries[i+1:]...)
	return true
}

// Parse reads a list from r. It accepts only this package's own format: versions 1 and 2 (a title ID only in 2), known fields only, valid
// entries, no duplicate names, at most MaxEntries entries and MaxFileBytes bytes, and nothing after the JSON value.
func Parse(r io.Reader) (*List, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("the game list is larger than %d KiB", MaxFileBytes>>10)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f struct {
		Version int `json:"version"`
		Games   []struct {
			Entry
			TitleValue json.RawMessage `json:"title_id"` // Detect presence even when the value is empty or null.
		} `json:"games"`
	}
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("the game list is not valid: %w", err)
	}
	if dec.More() {
		return nil, errors.New("the game list has data after its end")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("the game list has data after its end")
	}
	if f.Version != versionWithoutTitle && f.Version != Version {
		return nil, fmt.Errorf("the game list has version %d; this app reads versions %d and %d", f.Version, versionWithoutTitle, Version)
	}
	if len(f.Games) > MaxEntries {
		return nil, fmt.Errorf("the game list holds more than %d games", MaxEntries)
	}
	l := &List{}
	for i, saved := range f.Games {
		e := saved.Entry
		if saved.TitleValue != nil {
			if f.Version == versionWithoutTitle {
				return nil, fmt.Errorf("game %d has a title communication ID that requires version %d", i+1, Version)
			}
			var title *string
			if err := json.Unmarshal(saved.TitleValue, &title); err != nil || title == nil {
				return nil, fmt.Errorf("game %d has an invalid title communication ID", i+1)
			}
			e.TitleID = *title
		}
		e = Normalize(e)
		if err := Validate(e); err != nil {
			return nil, fmt.Errorf("game %d: %w", i+1, err)
		}
		if l.Index(e.Name) >= 0 {
			return nil, fmt.Errorf("game %d is a duplicate", i+1)
		}
		l.Entries = append(l.Entries, e)
	}
	return l, nil
}

// Marshal renders the list in the file format, with a final newline.
func (l *List) Marshal() ([]byte, error) {
	games := l.Entries
	if games == nil {
		games = []Entry{}
	}
	version := versionWithoutTitle
	for _, e := range games {
		if e.TitleID != "" {
			version = Version
			break
		}
	}
	b, err := json.MarshalIndent(fileFormat{Version: version, Games: games}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// PathFor returns where the list lives for a settings file path: beside it.
func PathFor(settingsPath string) string { return filepath.Join(filepath.Dir(settingsPath), FileName) }

// Load reads the list at path. A missing file is an empty list.
func Load(path string) (*List, error) {
	fh, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return &List{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	l, err := Parse(fh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// Save writes the list to path atomically: a temporary file in the same folder, mode 0600, then a rename over the old file.
// It creates the folder (0700).
func Save(path string, l *List) error {
	b, err := l.Marshal()
	if err != nil {
		return err
	}
	if len(b) > MaxFileBytes {
		return fmt.Errorf("the game list is larger than %d KiB", MaxFileBytes>>10)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("game list: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+FileName+".*")
	if err != nil {
		return fmt.Errorf("game list: %w", err)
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
		return fmt.Errorf("game list %s: %w", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("game list: %w", err)
	}
	// Make the rename itself durable. Some systems cannot sync a folder; the file is already in place, so that is not an error.
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
