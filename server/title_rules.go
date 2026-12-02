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

// Per-title rules (-title-rules FILE). The peer and relay switches apply (peerOff, relayOff), and so do the room limits
// max_rooms, max_room_size and max_player_rooms (limitsFor). max_players is read, checked and shown but not applied.
// Rules only tighten: peer or relay true never undoes -no-peer-titles or a relay that is off for the whole server, and a
// room limit never raises the server's own value.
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

// rulesNow is the current rules snapshot, nil without a rules file. A decision reads it once and works from that one
// value, so a SIGHUP reload between two reads can never combine two files; the reload applies to the next decision,
// and what was decided before (a HELLO_ACK, a route, an open stream) stays.
func (s *Server) rulesNow() *titleRules {
	if st := s.titleRules.Load(); st != nil {
		return st.rules
	}
	return nil
}

// ruleIn is the rule in force for a title in rs: its own entry when the file has one, else the defaults. ok is false
// without a rules file (rs nil), or when the title has no entry and the file no defaults.
func ruleIn(rs *titleRules, commID string) (titleRule, bool) {
	if rs == nil {
		return titleRule{}, false
	}
	if r, ok := rs.titles[commID]; ok {
		return r, true
	}
	return rs.defaults, rs.hasDefaults
}

// peerRelayOffIn answers both switches for a title from one snapshot rs. peer: the server keeps out of this title's
// peer traffic (no UDP probe, no relay, no relay route), for a title in -no-peer-titles or whose rule has peer false.
// relay: the relay carries nothing for this title, when peer is true or the rule has relay false; the UDP probe still
// works when only the relay is off. Whether the relay runs at all (-relay) is checked by the callers. The caller holds
// s.mu (noPeer is read under it).
func (s *Server) peerRelayOffIn(rs *titleRules, commID string) (peer, relay bool) {
	r, ok := ruleIn(rs, commID)
	peer = s.noPeer[commID] || (ok && r.Peer != nil && !*r.Peer)
	relay = peer || (ok && r.Relay != nil && !*r.Relay)
	return peer, relay
}

// peerRelayOff is peerRelayOffIn on the current snapshot, read once. The caller holds s.mu.
func (s *Server) peerRelayOff(commID string) (peer, relay bool) {
	return s.peerRelayOffIn(s.rulesNow(), commID)
}

// peerOff is the peer half of peerRelayOff. The caller holds s.mu.
func (s *Server) peerOff(commID string) bool {
	peer, _ := s.peerRelayOff(commID)
	return peer
}

// relayOff is the relay half of peerRelayOff. The caller holds s.mu.
func (s *Server) relayOff(commID string) bool {
	_, relay := s.peerRelayOff(commID)
	return relay
}

// relayOffPair says the relay carries nothing between titles a and b: relayOff for either, both read from one
// snapshot. The caller holds s.mu.
func (s *Server) relayOffPair(a, b string) bool {
	rs := s.rulesNow()
	_, offA := s.peerRelayOffIn(rs, a)
	_, offB := s.peerRelayOffIn(rs, b)
	return offA || offB
}

// roomLimits are the room limits in force for one title; 0 is no limit.
type roomLimits struct {
	rooms       int // open rooms of the title (the server-wide -max-rooms is checked on its own as well)
	roomSize    int // largest max a CREATE_ROOM may ask for
	playerRooms int // rooms one player of the title may be in at once
}

// tighter is the stricter of a rule value and the server's own, where 0 on either side means no limit.
func tighter(rule, global int) int {
	if rule <= 0 {
		return max(global, 0)
	}
	if global <= 0 {
		return rule
	}
	return min(rule, global)
}

// limitsIn is the room limits for a title from one snapshot rs: min(rule, server value), the title's own entry
// replacing the defaults as a whole. Without a rules file, or with no rule for the title, it is the server's own
// values. The caller holds s.mu (the server values are read under it).
func (s *Server) limitsIn(rs *titleRules, commID string) roomLimits {
	l := roomLimits{playerRooms: max(s.maxPlayerRooms, 0)}
	r, ok := ruleIn(rs, commID)
	if !ok {
		return l
	}
	if r.MaxRooms > 0 { // without it only the server-wide -max-rooms applies, as without rules
		l.rooms = tighter(r.MaxRooms, s.maxRooms)
	}
	l.roomSize = r.MaxRoomSize // the server has no room size limit of its own beyond the u8
	l.playerRooms = tighter(r.MaxPlayerRooms, s.maxPlayerRooms)
	return l
}

// limitsFor is limitsIn on the current snapshot, read once, so one request never mixes two files. A reload applies to
// the next create or join; rooms already open stay open. The caller holds s.mu.
func (s *Server) limitsFor(commID string) roomLimits {
	return s.limitsIn(s.rulesNow(), commID)
}

// roomAdded and roomRemoved keep titleRooms, the open rooms per title, in step with s.rooms. They are the only places a
// room enters or leaves s.rooms (createRoom and leave). The caller holds s.mu.
func (s *Server) roomAdded(r *room) {
	s.rooms[r.id] = r
	s.titleRooms[r.commID]++
}

func (s *Server) roomRemoved(r *room) {
	if _, ok := s.rooms[r.id]; !ok {
		return
	}
	delete(s.rooms, r.id)
	if s.titleRooms[r.commID]--; s.titleRooms[r.commID] <= 0 {
		delete(s.titleRooms, r.commID)
	}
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
