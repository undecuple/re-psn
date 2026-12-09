// Package games keeps the user's own list of games: the name the player gives each one, the saved server it plays on, and
// optionally the online ID to use there, the title communication ID, and the program Play starts with its arguments. The
// list is a small JSON file beside the settings file. It holds no keys and no tokens, and nothing in this package touches the
// network or starts a program. Only the player sets a program, in the app's Games panel; see CheckProgram.
package games

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	slashpath "path"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/undecuple/re-psn/app/internal/config"
	"github.com/undecuple/re-psn/app/internal/servers"
)

// FileName is the list's name, in the same folder as the settings file.
const FileName = "games.json"

const (
	// Version is the file format version that supports a program per game, with its arguments, AllowShared and its
	// confirmation. It is written only while some entry has one, so a list without programs stays readable by app builds
	// that know only versions 1 and 2.
	Version             = 3
	versionWithoutTitle = 1
	// versionWithTitle is the file format with a title communication ID but no program. A list is written in the oldest
	// version that holds it, so app builds that know only that version can still read it.
	versionWithTitle = 2
	// MaxTitleIDBytes is the longest title communication ID.
	MaxTitleIDBytes = 12
	// MaxEntries is the most games a list may hold.
	MaxEntries = 64
	// MaxFileBytes is the largest list file the app reads.
	MaxFileBytes = 64 << 10
	// MaxNameRunes is the longest game name.
	MaxNameRunes = 64
	// MaxProgramBytes is the longest program path.
	MaxProgramBytes = 4096
	// MaxArgs is the most arguments a game's program gets, and MaxArgBytes the longest one.
	MaxArgs     = 32
	MaxArgBytes = 1024
)

// AllowSharedOption is the Games panel's name for Entry.AllowShared, so a refusal can point to it.
const AllowSharedOption = "Allow this program even though other users can change it or its folders"

// allowSharedHint ends a refusal that AllowShared would lift. It says what the option risks, not only that it exists.
const allowSharedHint = "; if this is a shared drive or folder you trust, turn on \"" + AllowSharedOption + "\" for this game in Add game or Edit, which lets anyone who can change it decide what Play runs"

// Entry is one game. Server and StatusURL are the key of a saved server (see servers.Key), not a copy of its other fields.
// PlayerName may be empty: the game then uses the name in the app's settings. Program is the absolute path of the program
// Play starts, empty for none; Args are its arguments, one per box as the player typed them. Confirmed is set once the
// player has confirmed that program at Play; it counts only while the file is still the one confirmed (see Stamp).
// AllowShared lifts the owner and permission checks on the program and its folders (see CheckProgram) for this game only;
// only the player sets it, in the Games panel, and it needs a program.
type Entry struct {
	Name        string   `json:"name"`
	Server      string   `json:"server"`
	StatusURL   string   `json:"status_url,omitempty"`
	PlayerName  string   `json:"player_name,omitempty"`
	TitleID     string   `json:"title_id,omitempty"`
	Program     string   `json:"program,omitempty"`
	Args        []string `json:"args,omitempty"`
	AllowShared bool     `json:"allow_shared,omitempty"`
	Confirmed   *Stamp   `json:"program_confirmed,omitempty"`
}

// Stamp identifies a program file as the player confirmed it: its resolved path, size in bytes, modification time in
// Unix nanoseconds, and File, which names the file itself on this system (see fileIdentity): on Linux its device, inode
// and change time, on Windows its volume serial number, file index and change time. Replacing the file, or writing to it
// even with the same size and an old modification time put back, changes the stamp.
type Stamp struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime_ns"`
	File    string `json:"file"`
	Launch  string `json:"launch"` // LaunchKey of the game: the program path, the arguments and AllowShared as confirmed
}

// StampOf is the stamp of e's program file at path (already resolved), as fi describes it, with e's arguments.
func StampOf(e Entry, path string, fi fs.FileInfo) (Stamp, error) {
	id, err := fileIdentity(path, fi)
	if err != nil {
		return Stamp{}, fmt.Errorf("the program %s cannot be read", path)
	}
	return Stamp{Path: path, Size: fi.Size(), ModTime: fi.ModTime().UnixNano(), File: id, Launch: LaunchKey(e)}, nil
}

// Token is the stamp as one short string, so a confirmation can name exactly the file it was asked about.
func (s Stamp) Token() string {
	sum := sha256.Sum256([]byte(s.Path + "\x00" + strconv.FormatInt(s.Size, 10) + "\x00" + strconv.FormatInt(s.ModTime, 10) + "\x00" + s.File + "\x00" + s.Launch))
	return hex.EncodeToString(sum[:12])
}

// ConfirmedFor reports whether the player has confirmed this game's program and arguments as they are now, described by
// stamp.
func (e Entry) ConfirmedFor(stamp Stamp) bool {
	return e.Program != "" && e.Confirmed != nil && *e.Confirmed == stamp && stamp.Path == e.Program && stamp.Launch == LaunchKey(e)
}

// LaunchKey names what Play would start for e: its program, its arguments and whether AllowShared is on. The page sends
// back the key it was shown, so an edit made since (in another tab, say) makes Play refuse instead of starting something
// the page did not show; and since the stamp holds the key, turning AllowShared on or off drops the confirmation. Every
// field is length-prefixed, so no two different entries give the same input to the hash, whatever bytes they hold.
func LaunchKey(e Entry) string {
	h := sha256.New()
	field := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	field([]byte("re-psn launch key 2"))
	field([]byte(e.Program))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(e.Args))))
	for _, a := range e.Args {
		field([]byte(a))
	}
	if e.AllowShared {
		field([]byte{1})
	} else {
		field([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// unseen reports a character that shows as nothing or as a line break where a path or argument is displayed, so text
// with it would not look like what it is: control and text-direction characters, the line and paragraph separators
// (U+2028, U+2029), and the invisible default-ignorable ones: soft hyphen (U+00AD), combining grapheme joiner (U+034F),
// Mongolian vowel separator (U+180E), zero-width space, non-joiner and joiner (U+200B to U+200D), word joiner and invisible
// operators (U+2060 to U+2064), zero-width no-break space (U+FEFF), and the variation selectors (U+FE00 to U+FE0F and
// U+E0100 to U+E01EF).
func unseen(r rune) bool {
	switch {
	case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
		return true
	case r == 0x2028, r == 0x2029, r == 0x00AD, r == 0x034F, r == 0x180E, r == 0xFEFF:
		return true
	case r >= 0x200B && r <= 0x200D, r >= 0x2060 && r <= 0x2064, r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true
	}
	return false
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
	if e.Program = strings.TrimSpace(e.Program); e.Program != "" {
		e.Program = filepath.Clean(e.Program)
	}
	if len(e.Args) == 0 {
		e.Args = nil
	} else {
		e.Args = append([]string(nil), e.Args...)
	}
	// A confirmation belongs to one path: it is dropped when the program changes or is cleared.
	if e.Confirmed != nil && (e.Program == "" || e.Confirmed.Path != e.Program || e.Confirmed.Launch != LaunchKey(e)) {
		e.Confirmed = nil
	}
	return e
}

// windowsDevices are names Windows treats as devices in any folder and with any extension.
var windowsDevices = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

func init() {
	for _, n := range "123456789" {
		windowsDevices["COM"+string(n)] = true
		windowsDevices["LPT"+string(n)] = true
	}
}

// ProgramPath checks a program path without looking at the disk, under the rules of the system goos ("windows" or any
// other): at most MaxProgramBytes of valid text without a character unseen reports, absolute and already clean
// (no empty, . or .. parts). On Windows it must start with a drive letter, such as C:\, and end in .exe: a .bat or .cmd file
// would run through cmd.exe, which is a shell, so it is refused. No other form (\\server\share, \\?\) is accepted, nor a
// ':' after the drive (a stream), a device name such as CON or COM1 as any part (with or without an extension), or a part
// that ends in '.' or ' ' (Windows drops those, so the path would not name what it shows).
func ProgramPath(path, goos string) error {
	if path == "" {
		return errors.New("the program path is empty")
	}
	if len(path) > MaxProgramBytes || !utf8.ValidString(path) {
		return fmt.Errorf("the program path must be valid text of at most %d bytes", MaxProgramBytes)
	}
	for _, r := range path {
		if unseen(r) {
			return errors.New("the program path has a control, text-direction, line-separator or invisible character")
		}
	}
	var rest string
	sep := "/"
	if goos == "windows" {
		sep = "\\"
		if len(path) < 4 || !(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z') || path[1] != ':' || path[2] != '\\' || strings.Contains(path, "/") {
			return errors.New("the program must be a full path starting with a drive letter, such as C:\\Games\\game.exe")
		}
		rest = path[3:]
		if strings.Contains(rest, ":") {
			return errors.New("the program path has a ':' after the drive letter")
		}
		if !strings.EqualFold(filepath.Ext(strings.ReplaceAll(path, "\\", "/")), ".exe") {
			return errors.New("on Windows the program must be an .exe file; a .bat or .cmd file would run through a shell")
		}
	} else {
		if !strings.HasPrefix(path, "/") || len(path) < 2 {
			return errors.New("the program must be a full path starting with /, such as /home/me/games/game")
		}
		rest = path[1:]
	}
	for _, part := range strings.Split(rest, sep) {
		if part == "" || part == "." || part == ".." {
			return errors.New("the program path must be written in full, without empty, . or .. parts")
		}
		if goos != "windows" {
			continue
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return errors.New("a part of the program path ends in '.' or a space, which Windows drops")
		}
		base, _, _ := strings.Cut(part, ".")
		if windowsDevices[strings.ToUpper(strings.TrimRight(base, " "))] {
			return fmt.Errorf("%q in the program path is a Windows device name", part)
		}
	}
	return nil
}

// CheckProgram checks a program path before it is saved or started, and returns the path with every link resolved and
// what stat found there. The path follows ProgramPath's rules for goos; resolve (filepath.EvalSymlinks) must succeed and
// its result follow them too; that file must be a regular file, not a directory or device. On systems other than Windows
// it must have an executable bit, no write permission for group or others, and belong to self (the app's user) or to
// root; and so must every folder above it up to /, except that a folder with the sticky bit (such as /tmp) may be
// writable by others. allowShared (Entry.AllowShared) lifts only those owner and write-permission checks, on the file and
// its folders; every other rule stays. A refusal it would lift names the path and the option. owner reports a file's
// owner, false when the system has none to report.
func CheckProgram(path, goos string, allowShared bool, resolve func(string) (string, error), stat func(string) (fs.FileInfo, error), owner func(fs.FileInfo) (int, bool), self int) (string, fs.FileInfo, error) {
	if err := ProgramPath(path, goos); err != nil {
		return "", nil, err
	}
	real, err := resolve(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, fmt.Errorf("there is no file at %s", path)
	}
	if err != nil {
		return "", nil, fmt.Errorf("the program %s cannot be read", path)
	}
	if err := ProgramPath(real, goos); err != nil {
		return "", nil, fmt.Errorf("%s leads to %s: %w", path, real, err)
	}
	fi, err := stat(real)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, fmt.Errorf("there is no file at %s", real)
	}
	if err != nil {
		return "", nil, fmt.Errorf("the program %s cannot be read", real)
	}
	if !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", real)
	}
	if goos != "windows" {
		if fi.Mode().Perm()&0o111 == 0 {
			return "", nil, fmt.Errorf("%s is not marked as a program that can be run (chmod +x)", real)
		}
		if allowShared {
			return real, fi, nil
		}
		if fi.Mode().Perm()&0o022 != 0 {
			return "", nil, fmt.Errorf("%s can be changed by other users (group or others may write to it); remove that with chmod go-w%s", real, allowSharedHint)
		}
		if uid, ok := owner(fi); ok && uid != self && uid != 0 {
			return "", nil, fmt.Errorf("%s belongs to another user; use a program that belongs to you or to root%s", real, allowSharedHint)
		}
		// Every folder above it, up to /: whoever can write to one can put another file in the program's place.
		for dir := slashpath.Dir(real); ; dir = slashpath.Dir(dir) {
			di, err := stat(dir)
			if err != nil {
				return "", nil, fmt.Errorf("the folder %s cannot be read", dir)
			}
			if di.Mode().Perm()&0o022 != 0 && di.Mode()&fs.ModeSticky == 0 {
				return "", nil, fmt.Errorf("the folder %s can be changed by other users (group or others may write to it); keep the program in a folder only you can change%s", dir, allowSharedHint)
			}
			if uid, ok := owner(di); ok && uid != self && uid != 0 {
				return "", nil, fmt.Errorf("the folder %s belongs to another user; keep the program in folders that belong to you or to root%s", dir, allowSharedHint)
			}
			if dir == "/" {
				break
			}
		}
	}
	return real, fi, nil
}

// CheckLocalProgram is CheckProgram for this computer's system, files and user.
func CheckLocalProgram(path string, allowShared bool) (string, fs.FileInfo, error) {
	return CheckProgram(path, runtime.GOOS, allowShared, filepath.EvalSymlinks, os.Stat, fileOwner, os.Getuid())
}

// checkArgs checks a program's arguments: at most MaxArgs, each 1 to MaxArgBytes bytes of valid text without a character
// unseen reports. They are passed as they are, one argument each, and never read by a shell.
func checkArgs(args []string) error {
	if len(args) > MaxArgs {
		return fmt.Errorf("a game's program takes at most %d arguments", MaxArgs)
	}
	for i, a := range args {
		if a == "" || len(a) > MaxArgBytes || !utf8.ValidString(a) {
			return fmt.Errorf("argument %d must be 1 to %d bytes of text", i+1, MaxArgBytes)
		}
		for _, r := range a {
			if unseen(r) {
				return fmt.Errorf("argument %d has a control, text-direction, line-separator or invisible character", i+1)
			}
		}
	}
	return nil
}

// Validate reports whether e is acceptable as it is; Normalize it first.
func Validate(e Entry) error {
	if !reflect.DeepEqual(e, Normalize(e)) {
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
	if e.Program == "" {
		if e.Args != nil {
			return errors.New("arguments need a program to pass them to")
		}
		if e.AllowShared {
			return errors.New("allowing a program in folders others can change needs a program")
		}
		return nil
	}
	if err := ProgramPath(e.Program, runtime.GOOS); err != nil {
		return err
	}
	return checkArgs(e.Args)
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

// Replace puts e in place of the game named old, after normalizing and validating it, keeping its position. Renaming onto
// another game's name is an error. A program confirmation carries over only while the program path stays the same.
func (l *List) Replace(old string, e Entry) error {
	i := l.Index(strings.TrimSpace(old))
	if i < 0 {
		return errors.New("that game is not in the list")
	}
	// A confirmation carries over only while the program and its arguments stay exactly the same.
	e.Confirmed = nil
	if prev := l.Entries[i]; prev.Program != "" && LaunchKey(prev) == LaunchKey(Normalize(e)) {
		e.Confirmed = prev.Confirmed
	}
	e = Normalize(e)
	if err := Validate(e); err != nil {
		return err
	}
	if j := l.Index(e.Name); j >= 0 && j != i {
		return errors.New("a game with that name is already in the list")
	}
	l.Entries[i] = e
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

// Parse reads a list from r. It accepts only this package's own format: versions 1 to 3 (a title ID from 2, a program, its
// arguments, AllowShared and its confirmation only in 3), known fields only, valid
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
	if f.Version < versionWithoutTitle || f.Version > Version {
		return nil, fmt.Errorf("the game list has version %d; this app reads versions %d to %d", f.Version, versionWithoutTitle, Version)
	}
	if len(f.Games) > MaxEntries {
		return nil, fmt.Errorf("the game list holds more than %d games", MaxEntries)
	}
	l := &List{}
	for i, saved := range f.Games {
		e := saved.Entry
		if saved.TitleValue != nil {
			if f.Version == versionWithoutTitle {
				return nil, fmt.Errorf("game %d has a title communication ID that requires version %d", i+1, versionWithTitle)
			}
			var title *string
			if err := json.Unmarshal(saved.TitleValue, &title); err != nil || title == nil {
				return nil, fmt.Errorf("game %d has an invalid title communication ID", i+1)
			}
			e.TitleID = *title
		}
		if f.Version < Version && (e.Program != "" || e.Args != nil || e.AllowShared || e.Confirmed != nil) {
			return nil, fmt.Errorf("game %d has a program that requires version %d", i+1, Version)
		}
		// A confirmation for another path, or with no program, was never written by the app: refuse the file. One whose
		// launch key no longer matches (arguments or the folder option edited by hand, or a key from an earlier build
		// that hashed it differently) is dropped instead, so that game asks for the confirmation again.
		if e.Confirmed != nil && (strings.TrimSpace(e.Program) == "" || e.Confirmed.Path != filepath.Clean(strings.TrimSpace(e.Program))) {
			return nil, fmt.Errorf("game %d has a program confirmation for another program", i+1)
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
		if e.Program != "" || e.Args != nil || e.AllowShared || e.Confirmed != nil {
			version = Version
			break
		}
		if e.TitleID != "" {
			version = versionWithTitle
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
	return writeFile(path, b, "game list")
}

// writeFile replaces the file at path with b atomically: a temporary file in the same folder, mode 0600, then a rename
// over the old file. It creates the folder (0700). what names the file in errors.
func writeFile(path string, b []byte, what string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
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
		return fmt.Errorf("%s %s: %w", what, tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	// Make the rename itself durable. Some systems cannot sync a folder; the file is already in place, so that is not an error.
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}
