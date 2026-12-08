// Package launch starts a saved game's program when the player presses Play. It builds the program's environment from
// checked values only and starts the program directly: no shell, no search of PATH, no input, and its output discarded.
// The app does not wait on the program or read anything back from it.
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/undecuple/re-psn/app/internal/addlink"
)

// Prefix starts every environment variable the app sets for a game. Every variable with it is removed from the app's own
// environment before the checked ones are added, so nothing set elsewhere reaches the game under these names.
const Prefix = "PSNR_"

// Values are what Play passes to a game. Server is required; Title and Room may be empty and are then not set.
type Values struct {
	Server string // host:port, sent as PSNR_SERVER
	Title  string // title ID, sent as PSNR_TITLE
	Room   string // room ID, sent as PSNR_ROOM
}

var titlePattern = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}_[0-9]{2}$`)

// CheckServer checks a game server as host:port under the rules of an add link: a host name of letters, digits, - and .,
// or a literal IPv4 address, or an IPv6 address in brackets; then a port from 1 to 65535 in decimal. It must already be in
// that normal form, with the port written out.
func CheckServer(s string) error {
	if got, err := addlink.ServerPort(s); err != nil || got != s {
		return fmt.Errorf("the server %q is not a plain host name or address with a port, so it is not given to the game", s)
	}
	return nil
}

// CheckTitle checks a title ID: 4 capital letters, 5 digits, _ and 2 digits, such as NPWR00860_00.
func CheckTitle(s string) error {
	if !titlePattern.MatchString(s) {
		return fmt.Errorf("the title ID %q is not 4 capital letters, 5 digits, _ and 2 digits (such as NPWR00860_00), so it is not given to the game", s)
	}
	return nil
}

// CheckRoom checks a room ID for a game: a decimal number from 1 to 4294967295 without a sign or leading zero.
func CheckRoom(s string) error {
	if s == "" || s[0] == '0' || strings.Trim(s, "0123456789") != "" {
		return fmt.Errorf("the room %q is not a room number from 1 to 4294967295, so it is not given to the game", s)
	}
	if _, err := strconv.ParseUint(s, 10, 32); err != nil {
		return fmt.Errorf("the room %q is not a room number from 1 to 4294967295, so it is not given to the game", s)
	}
	return nil
}

// Env is base with every PSNR_ variable removed (in any letter case, since Windows does not tell them apart), then
// PSNR_SERVER, and PSNR_TITLE and PSNR_ROOM when set. Each value is checked first; one that fails its check is an error
// saying why, and nothing is returned. Nothing is quoted or escaped, because no shell reads the values.
func Env(base []string, v Values) ([]string, error) {
	if err := CheckServer(v.Server); err != nil {
		return nil, err
	}
	if v.Title != "" {
		if err := CheckTitle(v.Title); err != nil {
			return nil, err
		}
	}
	if v.Room != "" {
		if err := CheckRoom(v.Room); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(base)+3)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(name), Prefix) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "PSNR_SERVER="+v.Server)
	if v.Title != "" {
		out = append(out, "PSNR_TITLE="+v.Title)
	}
	if v.Room != "" {
		out = append(out, "PSNR_ROOM="+v.Room)
	}
	return out, nil
}

// Command is one start of a game's program: its absolute path, the arguments after it and the whole environment.
type Command struct {
	Program string
	Args    []string
	Env     []string
}

// Cmd is the process to start: Path is the program itself (no PATH search), argv is the program then Args exactly, the
// working folder is the program's own, there is no input, and output goes nowhere. It is detached from the app (see
// detach), so closing the app or its terminal does not stop the game.
func (c Command) Cmd() (*exec.Cmd, error) {
	if !filepath.IsAbs(c.Program) {
		return nil, errors.New("the program path is not absolute")
	}
	cmd := &exec.Cmd{
		Path:   c.Program,
		Args:   append([]string{c.Program}, c.Args...),
		Env:    append([]string(nil), c.Env...),
		Dir:    filepath.Dir(c.Program),
		Stdin:  nil, // the null device
		Stdout: nil,
		Stderr: nil,
	}
	detach(cmd)
	return cmd, nil
}

// Start starts the command and returns once the program is running. The program gets no descriptor from the app beyond
// its standard input and output (see closeInherited). A background wait collects its exit, so no finished
// process is left behind; its result is not read.
func Start(c Command) error {
	cmd, err := c.Cmd()
	if err != nil {
		return err
	}
	closeInherited()
	if err := cmd.Start(); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return errors.New("the program could not be started: permission denied")
		}
		return errors.New("the program could not be started")
	}
	go cmd.Wait()
	return nil
}
