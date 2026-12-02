package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
)

// Per-title rules (-title-rules FILE). This step only reads, checks and shows the file: no rule is applied to any
// limit yet, so a server with a rules file behaves exactly like one without.
//
// The file is one JSON object, at most maxRulesFile bytes and maxRuleTitles titles. Unknown fields, duplicate keys,
// a wrong version, a value out of range or anything after the object reject the whole file. A zero or nil field
// means "not set": the server's own value stays.
const (
	maxRulesFile  = 64 << 10
	maxRuleTitles = 256
	maxRuleNote   = 80
)

// titleRule is one set of rules. A zero number or a nil switch is not set.
type titleRule struct {
	MaxRooms       int
	MaxRoomSize    int
	MaxPlayerRooms int
	MaxPlayers     int
	Peer           *bool
	Relay          *bool
	Note           string // for the operator; never sent to clients and never shown
}

// titleRules is an immutable snapshot of a loaded file.
type titleRules struct {
	defaults    titleRule
	hasDefaults bool
	titles      map[string]titleRule
}

// titleRulesState is what the server holds: the last good rules and whether the latest reload failed.
type titleRulesState struct {
	rules        *titleRules
	reloadFailed bool
}

func validTitleID(id string) bool {
	if id == "" || len(id) > 12 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

// loadTitleRules reads and checks the file. Errors name the file and the first problem, never its contents.
func loadTitleRules(path string) (*titleRules, error) {
	b, err := openPassFile("title rules file", path, maxRulesFile)
	if err != nil {
		return nil, err
	}
	r, err := parseTitleRules(b)
	if err != nil {
		return nil, fmt.Errorf("title rules file %s: %w", path, err)
	}
	return r, nil
}

func parseTitleRules(b []byte) (*titleRules, error) {
	if len(b) > maxRulesFile {
		return nil, fmt.Errorf("larger than %d bytes", maxRulesFile)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	p := &ruleParser{dec: dec}
	out := &titleRules{titles: map[string]titleRule{}}
	version := false
	err := p.object("the file", func(key string) error {
		switch key {
		case "version":
			n, err := p.integer("version", 1, 1)
			if err != nil {
				return err
			}
			version = n == 1
		case "defaults":
			rule, err := p.rule("defaults")
			if err != nil {
				return err
			}
			out.defaults, out.hasDefaults = rule, true
		case "titles":
			return p.object("titles", func(id string) error {
				if !validTitleID(id) {
					return errors.New("titles: a key is not a communication ID (1 to 12 printable ASCII bytes)")
				}
				if len(out.titles) >= maxRuleTitles {
					return fmt.Errorf("titles: more than %d titles", maxRuleTitles)
				}
				rule, err := p.rule("title " + id)
				if err != nil {
					return err
				}
				out.titles[id] = rule
				return nil
			})
		default:
			return fmt.Errorf("unknown top-level field %s", shortKey(key))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("something follows the JSON object")
	}
	if !version {
		return nil, errors.New("version is missing (it must be 1)")
	}
	return out, nil
}

func shortKey(k string) string {
	if len(k) > 24 {
		k = k[:24] + "..."
	}
	return strconv.Quote(k)
}

type ruleParser struct{ dec *json.Decoder }

// object reads one JSON object, rejecting a duplicate key, and calls f for each key with the decoder at its value.
func (p *ruleParser) object(where string, f func(key string) error) error {
	t, err := p.dec.Token()
	if err != nil {
		return errors.New("not valid JSON")
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("%s must be a JSON object", where)
	}
	seen := map[string]bool{}
	for p.dec.More() {
		kt, err := p.dec.Token()
		if err != nil {
			return errors.New("not valid JSON")
		}
		key, ok := kt.(string)
		if !ok {
			return errors.New("not valid JSON")
		}
		if seen[key] {
			return fmt.Errorf("%s: field %s listed twice", where, shortKey(key))
		}
		seen[key] = true
		if err := f(key); err != nil {
			return err
		}
	}
	if _, err := p.dec.Token(); err != nil { // the closing brace
		return errors.New("not valid JSON")
	}
	return nil
}

func (p *ruleParser) integer(name string, lo, hi int) (int, error) {
	t, err := p.dec.Token()
	if err != nil {
		return 0, errors.New("not valid JSON")
	}
	num, ok := t.(json.Number)
	if !ok {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}
	n, err := strconv.Atoi(num.String())
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}
	if n < lo || n > hi {
		return 0, fmt.Errorf("%s must be from %d to %d", name, lo, hi)
	}
	return n, nil
}

func (p *ruleParser) boolean(name string) (*bool, error) {
	t, err := p.dec.Token()
	if err != nil {
		return nil, errors.New("not valid JSON")
	}
	v, ok := t.(bool)
	if !ok {
		return nil, fmt.Errorf("%s must be true or false", name)
	}
	return &v, nil
}

// rule reads one rule object; where names it in errors.
func (p *ruleParser) rule(where string) (titleRule, error) {
	var r titleRule
	err := p.object(where, func(key string) error {
		var err error
		name := where + ": " + key
		switch key {
		case "max_rooms":
			r.MaxRooms, err = p.integer(name, 1, 100000)
		case "max_room_size":
			r.MaxRoomSize, err = p.integer(name, 1, 255)
		case "max_player_rooms":
			r.MaxPlayerRooms, err = p.integer(name, 1, 64)
		case "max_players":
			r.MaxPlayers, err = p.integer(name, 1, 100000)
		case "peer":
			r.Peer, err = p.boolean(name)
		case "relay":
			r.Relay, err = p.boolean(name)
		case "note":
			t, terr := p.dec.Token()
			s, ok := t.(string)
			if terr != nil || !ok {
				return fmt.Errorf("%s must be text", name)
			}
			for i := 0; i < len(s); i++ {
				if s[i] < 0x20 || s[i] > 0x7e {
					return fmt.Errorf("%s must be printable ASCII", name)
				}
			}
			if len(s) > maxRuleNote {
				return fmt.Errorf("%s is longer than %d bytes", name, maxRuleNote)
			}
			r.Note = s
		default:
			return fmt.Errorf("%s: unknown field %s", where, shortKey(key))
		}
		return err
	})
	return r, err
}

// reloadTitleRules reads the file again (SIGHUP). On any error the last good rules stay, the state remembers that the
// reload failed, and the error is returned. Nothing is closed or evicted either way.
func (s *Server) reloadTitleRules(path string) error {
	old := s.titleRules.Load()
	if old == nil {
		return nil
	}
	r, err := loadTitleRules(path)
	if err != nil {
		s.titleRules.Store(&titleRulesState{rules: old.rules, reloadFailed: true})
		return err
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	return nil
}

// titleRuleJSON is one row of the rules shown on the status page: the rules as written, never the note. Zero or
// absent means not set (the server's own value stays).
type titleRuleJSON struct {
	Title          string `json:"title,omitempty"`
	Label          string `json:"label,omitempty"`
	Defaults       bool   `json:"defaults,omitempty"`
	MaxRooms       int    `json:"max_rooms,omitempty"`
	MaxRoomSize    int    `json:"max_room_size,omitempty"`
	MaxPlayerRooms int    `json:"max_player_rooms,omitempty"`
	MaxPlayers     int    `json:"max_players,omitempty"`
	Peer           *bool  `json:"peer,omitempty"`
	Relay          *bool  `json:"relay,omitempty"`
}

func (r titleRule) json() titleRuleJSON {
	return titleRuleJSON{MaxRooms: r.MaxRooms, MaxRoomSize: r.MaxRoomSize, MaxPlayerRooms: r.MaxPlayerRooms,
		MaxPlayers: r.MaxPlayers, Peer: r.Peer, Relay: r.Relay}
}

// statusRows lists the defaults row (when there is one) and then the titles, sorted by ID.
func (t *titleRules) statusRows() []titleRuleJSON {
	var out []titleRuleJSON
	if t.hasDefaults {
		d := t.defaults.json()
		d.Defaults = true
		out = append(out, d)
	}
	ids := make([]string, 0, len(t.titles))
	for id := range t.titles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		row := t.titles[id].json()
		row.Title = id
		row.Label, _, _ = titleLabel(id)
		out = append(out, row)
	}
	return out
}
