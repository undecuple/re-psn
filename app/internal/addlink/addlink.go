// Package addlink reads the app's re-psn:// links. re-psn://add?server=HOST[&port=PORT][&name=LABEL] fills in the Add
// server form; re-psn://join?server=HOST[:PORT]&title=TITLEID&room=ROOMID preselects a server, game and room on Play. A
// web page can offer such a link, so its text is untrusted. The parsers accept only these two actions with a plain host
// name or IP address, a port from 1 to 65535, a short printable label, a title ID and a room ID, and refuse everything
// else. A link only fills in the app's forms; nothing in this package saves, contacts, launches or changes anything.
package addlink

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Scheme is the link scheme the app registers.
	Scheme = "re-psn"
	// DefaultPort is the game port used when a link names none.
	DefaultPort = 36100
	// MaxLinkBytes is the longest link read at all.
	MaxLinkBytes = 2048
	// MaxNameRunes is the longest label, the same as the longest saved-server name.
	MaxNameRunes = 64
	// maxHostBytes is the longest DNS name.
	maxHostBytes = 253
)

// Offer is what a valid link asks for: a game server as host:port, and a label that may be empty.
type Offer struct {
	Server string `json:"server"`
	Name   string `json:"name"`
}

// ErrNotLink is returned for text that does not start with the re-psn: scheme.
var ErrNotLink = errors.New("not a re-psn link")

// IsLink reports whether s names the re-psn scheme. It says nothing about whether the link is valid.
func IsLink(s string) bool {
	return len(s) > len(Scheme) && strings.EqualFold(s[:len(Scheme)+1], Scheme+":")
}

// Action returns the action a link names in lower case ("add" or "join"), or "" when the text is not a link that passes
// the checks every action shares. It says nothing about whether the link's settings are valid.
func Action(raw string) string {
	u, err := parseURL(raw)
	if err != nil {
		return ""
	}
	switch action := strings.ToLower(u.Host); action {
	case "add", "join":
		return action
	}
	return ""
}

// parseURL makes the checks every action shares: the scheme, the length, plain printable ASCII, and no user, port, path
// or fragment beside the action.
func parseURL(raw string) (*url.URL, error) {
	if !IsLink(raw) {
		return nil, ErrNotLink
	}
	if len(raw) > MaxLinkBytes {
		return nil, errors.New("the link is too long")
	}
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c <= ' ' || c >= 0x7f || c == '#' {
			return nil, errors.New("the link has a space or a character that must be encoded")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != Scheme {
		return nil, errors.New("the link could not be read")
	}
	if u.Opaque != "" || u.User != nil || u.Port() != "" || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("the link is not in the form re-psn://add?server=HOST or re-psn://join?server=HOST")
	}
	return u, nil
}

// read checks a link for one action and returns its settings: only the keys named, each at most once.
func read(raw, action string, keys ...string) (url.Values, error) {
	u, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Host) {
	case action:
	case "add":
		return nil, errors.New("the link is an add link; it does not join a room")
	case "join":
		return nil, errors.New("the link is a join link; it does not add a server")
	default:
		return nil, errors.New("the link asks for something other than adding a server or joining a room; only add and join are supported")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errors.New("the link's settings could not be read")
	}
	for key, values := range q {
		known := false
		for _, k := range keys {
			known = known || key == k
		}
		if !known {
			return nil, errors.New("the link has a setting other than " + strings.Join(keys[:len(keys)-1], ", ") + " and " + keys[len(keys)-1])
		}
		if len(values) != 1 {
			return nil, errors.New("the link repeats a setting")
		}
	}
	return q, nil
}

// Parse reads one add link and returns its offer, or a plain error saying why it was refused. A join link is refused
// here; ParseJoin reads those.
func Parse(raw string) (Offer, error) {
	q, err := read(raw, "add", "server", "port", "name")
	if err != nil {
		return Offer{}, err
	}
	host, err := Host(q.Get("server"))
	if err != nil {
		return Offer{}, err
	}
	port := DefaultPort
	if _, ok := q["port"]; ok {
		if port, err = Port(q.Get("port")); err != nil {
			return Offer{}, err
		}
	}
	name := ""
	if _, ok := q["name"]; ok {
		if name, err = Name(q.Get("name")); err != nil {
			return Offer{}, err
		}
	}
	return Offer{Server: net.JoinHostPort(host, strconv.Itoa(port)), Name: name}, nil
}

// Host checks a server host: an IPv4 or IPv6 address (IPv6 with or without brackets, never with a zone) or a DNS name
// of letters, digits and hyphens whose last label starts with a letter. It returns the host in lower case without a trailing dot and without brackets.
func Host(s string) (string, error) {
	if s == "" {
		return "", errors.New("the link names no server")
	}
	if len(s) > maxHostBytes+2 {
		return "", errors.New("the server name is too long")
	}
	literal, bracketed := s, strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")
	if bracketed {
		literal = s[1 : len(s)-1]
	}
	if ip := net.ParseIP(literal); ip != nil && (!bracketed || strings.Contains(literal, ":")) {
		return ip.String(), nil
	}
	name := strings.TrimSuffix(strings.ToLower(s), ".")
	if name == "" || len(name) > maxHostBytes {
		return "", errors.New("the server is not a host name or an IP address")
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("the server is not a host name or an IP address")
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", errors.New("the server is not a host name or an IP address")
			}
		}
	}
	// Some resolvers read numbers in other forms as an address (127.1, 2130706433, 0x7f000001, 127.0.0.0x1, 010.0.0.1).
	// A name whose last label starts with a letter is never read that way, and a label in hex, octal or binary form is
	// refused anywhere in the name.
	if last := labels[len(labels)-1]; last[0] < 'a' || last[0] > 'z' {
		return "", errors.New("the server is not a host name or an IP address")
	}
	for _, label := range labels {
		if numberInOtherForm(label) {
			return "", errors.New("the server is not a host name or an IP address")
		}
	}
	return name, nil
}

// numberInOtherForm reports whether a label reads as a number with a base prefix or a leading zero (0x1f, 0o7, 0b1, 010),
// including one too large to fit. A plain decimal label such as 1 or 255 is not.
func numberInOtherForm(label string) bool {
	n, err := strconv.ParseUint(label, 0, 64)
	if errors.Is(err, strconv.ErrRange) {
		return !(label[0] >= '1' && label[0] <= '9' && strings.Trim(label, "0123456789") == "")
	}
	return err == nil && strconv.FormatUint(n, 10) != label
}

// Port checks a port: decimal digits without a sign or leading zero, from 1 to 65535.
func Port(s string) (int, error) {
	if s == "" || len(s) > 5 || s[0] == '0' || strings.Trim(s, "0123456789") != "" {
		return 0, errors.New("the port must be a number from 1 to 65535")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, errors.New("the port must be a number from 1 to 65535")
	}
	return n, nil
}

// Name checks a label: valid UTF-8, printable characters only (no control, format or direction characters), at most
// MaxNameRunes after trimming spaces. An empty label is allowed; the form then uses the host.
func Name(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errors.New("the name is not valid text")
	}
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxNameRunes {
		return "", errors.New("the name is longer than 64 characters")
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return "", errors.New("the name has a character that cannot be shown")
		}
	}
	return s, nil
}

// Link writes the offer back as its one canonical link. Parse(o.Link()) gives o again for any offer Parse returned.
func (o Offer) Link() string {
	host, port, err := net.SplitHostPort(o.Server)
	if err != nil {
		return ""
	}
	q := "server=" + url.QueryEscape(host) + "&port=" + port
	if o.Name != "" {
		q += "&name=" + url.QueryEscape(o.Name)
	}
	return Scheme + "://add?" + q
}

// Check reports whether o is exactly an offer that Parse could have returned. Use it on an offer that crossed a process
// boundary before showing it.
func Check(o Offer) error {
	got, err := Parse(o.Link())
	if err != nil {
		return err
	}
	if got != o {
		return errors.New("the server offer is not in its normal form")
	}
	return nil
}
