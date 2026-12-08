package addlink

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	// MaxTitleBytes is the longest title communication ID, the same as a saved game's.
	MaxTitleBytes = 12
	// maxRoomDigits is the most digits of a room ID: room IDs are unsigned 64-bit numbers counted up from 1.
	maxRoomDigits = 20
)

// Join is what a valid join link asks for: a game server as host:port, a title communication ID in upper case, and a room
// ID in decimal. It is a preselection only: the person presses a button before anything is saved or the link's server is contacted, and the app
// never joins the room or starts the game itself.
type Join struct {
	Server string `json:"server"`
	Title  string `json:"title"`
	Room   string `json:"room"`
}

// ParseJoin reads one join link, re-psn://join?server=HOST[:PORT]&title=TITLEID&room=ROOMID, and returns what it asks for,
// or a plain error saying why it was refused. All three settings are required, each once, and nothing else is accepted.
func ParseJoin(raw string) (Join, error) {
	q, err := read(raw, "join", "server", "title", "room")
	if err != nil {
		return Join{}, err
	}
	for _, key := range []string{"server", "title", "room"} {
		if _, ok := q[key]; !ok {
			return Join{}, errors.New("the link must name a server, a title and a room")
		}
	}
	server, err := ServerPort(q.Get("server"))
	if err != nil {
		return Join{}, err
	}
	title, err := Title(q.Get("title"))
	if err != nil {
		return Join{}, err
	}
	room, err := Room(q.Get("room"))
	if err != nil {
		return Join{}, err
	}
	return Join{Server: server, Title: title, Room: room}, nil
}

// ServerPort checks HOST or HOST:PORT under the same rules as an add link's server and port: an IPv6 address with a port
// is written in brackets, a bare IPv6 address has none, and no port means 36100. It returns host:port in normal form.
func ServerPort(s string) (string, error) {
	host, port := s, ""
	switch {
	case strings.HasPrefix(s, "[") && !strings.HasSuffix(s, "]"):
		h, p, err := net.SplitHostPort(s)
		if err != nil || !strings.HasPrefix(s, "["+h+"]:") {
			return "", errors.New("the server is not a host name or an IP address with an optional port")
		}
		host, port = "["+h+"]", p
	case strings.Count(s, ":") == 1:
		h, p, err := net.SplitHostPort(s)
		if err != nil {
			return "", errors.New("the server is not a host name or an IP address with an optional port")
		}
		host, port = h, p
	}
	h, err := Host(host)
	if err != nil {
		return "", err
	}
	n := DefaultPort
	if port != "" || strings.HasSuffix(s, ":") {
		if n, err = Port(port); err != nil {
			return "", err
		}
	}
	return net.JoinHostPort(h, strconv.Itoa(n)), nil
}

// Title checks a title communication ID: 1 to 12 letters, digits, - or _, as a saved game's. It returns it in upper case,
// as servers report it.
func Title(s string) (string, error) {
	if s == "" || len(s) > MaxTitleBytes {
		return "", errors.New("the title must be 1 to 12 letters, digits, - or _, such as NPWR00860_00")
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return "", errors.New("the title must be 1 to 12 letters, digits, - or _, such as NPWR00860_00")
		}
	}
	return strings.ToUpper(s), nil
}

// Room checks a room ID: decimal digits without a sign or leading zero, from 1 to 18446744073709551615, as the server
// numbers rooms and the app shows them.
func Room(s string) (string, error) {
	if s == "" || len(s) > maxRoomDigits || s[0] == '0' || strings.Trim(s, "0123456789") != "" {
		return "", errors.New("the room must be a room number from 1 to 18446744073709551615")
	}
	if _, err := strconv.ParseUint(s, 10, 64); err != nil {
		return "", errors.New("the room must be a room number from 1 to 18446744073709551615")
	}
	return s, nil
}

// Link writes the join request back as its one canonical link. ParseJoin(j.Link()) gives j again for any request
// ParseJoin returned.
func (j Join) Link() string {
	if _, _, err := net.SplitHostPort(j.Server); err != nil {
		return ""
	}
	return Scheme + "://join?server=" + url.QueryEscape(j.Server) + "&title=" + url.QueryEscape(j.Title) + "&room=" + url.QueryEscape(j.Room)
}

// CheckJoin reports whether j is exactly a request that ParseJoin could have returned. Use it on a request that crossed a
// process boundary before showing it.
func CheckJoin(j Join) error {
	got, err := ParseJoin(j.Link())
	if err != nil {
		return err
	}
	if got != j {
		return errors.New("the join request is not in its normal form")
	}
	return nil
}
