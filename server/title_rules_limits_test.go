package main

import (
	"os"
	"testing"
	"time"
)

const (
	titleA = "NPWR00001_00"
	titleB = "NPWR00002_00"
)

// checkTitleRooms recounts the open rooms per title from s.rooms and fails when titleRooms says otherwise.
func checkTitleRooms(t *testing.T, s *Server) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[string]int{}
	for _, r := range s.rooms {
		want[r.commID]++
	}
	if len(want) != len(s.titleRooms) {
		t.Fatalf("title room counts %v, recount %v", s.titleRooms, want)
	}
	for id, n := range want {
		if s.titleRooms[id] != n {
			t.Fatalf("title room counts %v, recount %v", s.titleRooms, want)
		}
	}
}

// createSized asks for a room of size max and returns the reply.
func createSized(c *tc, max uint8) res {
	w := &writer{}
	w.u8(max)
	w.u32(0)
	w.blob(nil)
	w.blob(nil)
	w.blob(nil)
	return call(c, msgCreateRoom, w.b)
}

func wantLimit(t *testing.T, x res, what string) {
	t.Helper()
	if x.rt != msgError {
		t.Fatalf("%s: got 0x%02X, want LIMIT_REACHED", what, x.rt)
	}
	if code := x.r.u32(); code != errLimitReached {
		t.Fatalf("%s: error %d, want %d", what, code, errLimitReached)
	}
}

func wantRoom(t *testing.T, x res, what string) uint64 {
	t.Helper()
	if x.rt != msgRoomJoined {
		t.Fatalf("%s: got 0x%02X, want ROOM_JOINED", what, x.rt)
	}
	return x.r.u64()
}

func leaveID(c *tc, room uint64) res {
	w := &writer{}
	w.u64(room)
	return call(c, msgLeaveRoom, w.b)
}

// waitRooms waits for the server to hold n rooms (a disconnect is cleaned up on the connection's goroutine).
func waitRooms(t *testing.T, s *Server, n int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		got := len(s.rooms)
		s.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d rooms, want %d", got, n)
		}
	}
}

// max_rooms refuses the next create of that title only, with the error the server-wide limit uses.
func TestMaxRoomsPerTitle(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":2}}}`)
	a1, a2, a3 := dial(t, addr, titleA, "a1", 3658), dial(t, addr, titleA, "a2", 3659), dial(t, addr, titleA, "a3", 3660)
	b := dial(t, addr, titleB, "b1", 3661)
	wantRoom(t, createSized(a1, 4), "first room")
	wantRoom(t, createSized(a2, 4), "second room")
	wantLimit(t, createSized(a3, 4), "third room of the title")
	for i := 0; i < 3; i++ {
		wantRoom(t, createSized(b, 4), "other title")
	}
	checkTitleRooms(t, s)
}

// A room closing frees its slot, whether the last member leaves or disconnects.
func TestTitleRoomCountOnLeaveAndDisconnect(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":1}}}`)
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleA, "bob", 3659)

	room := wantRoom(t, createSized(a, 4), "first room")
	wantLimit(t, createSized(b, 4), "second room")
	if x := leaveID(a, room); x.rt != msgOK {
		t.Fatalf("leave: 0x%02X", x.rt)
	}
	checkTitleRooms(t, s)
	wantRoom(t, createSized(b, 4), "room after a leave")
	wantLimit(t, createSized(a, 4), "second room again")

	b.conn.Close()
	waitRooms(t, s, 0)
	checkTitleRooms(t, s)
	wantRoom(t, createSized(a, 4), "room after a disconnect")
	checkTitleRooms(t, s)
}

// max_room_size refuses a larger room with LIMIT_REACHED; a room at the limit or below is made as asked.
func TestMaxRoomSizePerTitle(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_room_size":8}}}`)
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleB, "bob", 3659)
	wantLimit(t, createSized(a, 9), "room of 9")
	wantRoom(t, createSized(a, 8), "room of 8")
	wantRoom(t, createSized(a, 2), "room of 2")
	wantRoom(t, createSized(b, 255), "other title, room of 255")
	checkTitleRooms(t, s)
}

// max_player_rooms limits creates and joins of that title, with the error the server-wide per-player limit uses.
func TestMaxPlayerRoomsPerTitle(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_player_rooms":1}}}`)
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleA, "bob", 3659)
	room := wantRoom(t, createSized(a, 4), "alice's room")
	wantLimit(t, createSized(a, 4), "alice's second room")
	wantRoom(t, createSized(b, 4), "bob's room")
	wantLimit(t, joinID(b, room), "bob joining a second room")
	// The server-wide limit still holds for another title.
	c := dial(t, addr, titleB, "carol", 3660)
	for i := 0; i < 8; i++ {
		wantRoom(t, createSized(c, 4), "other title")
	}
	wantLimit(t, createSized(c, 4), "other title past -max-player-rooms")
	checkTitleRooms(t, s)
}

// A title's own entry replaces the defaults as a whole; the defaults apply to titles with no entry.
func TestTitleLimitsDefaultsVersusEntry(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"defaults":{"max_player_rooms":1,"max_room_size":4},"titles":{"`+titleA+`":{"max_rooms":5}}}`)
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleB, "bob", 3659)
	wantRoom(t, createSized(a, 16), "entry: no size rule")
	wantRoom(t, createSized(a, 16), "entry: no per-player rule beyond the server's 8")
	wantLimit(t, createSized(b, 5), "defaults: room of 5")
	wantRoom(t, createSized(b, 4), "defaults: room of 4")
	wantLimit(t, createSized(b, 4), "defaults: second room")
	s.mu.Lock()
	la, lb := s.limitsFor(titleA), s.limitsFor(titleB)
	s.mu.Unlock()
	if la != (roomLimits{rooms: 5, playerRooms: 8}) || lb != (roomLimits{roomSize: 4, playerRooms: 1}) {
		t.Fatalf("limits: %+v %+v", la, lb)
	}
}

// The effective value is the stricter of rule and server; a server value of 0 (no limit) lets the rule apply.
func TestTitleLimitsTightenOnly(t *testing.T) {
	s := NewServer(3, false)
	s.maxPlayerRooms = 2
	r, err := parseTitleRules([]byte(`{"version":1,"titles":{"A":{"max_rooms":50,"max_player_rooms":10},"B":{"max_rooms":2,"max_player_rooms":1}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.limitsIn(r, "A"); got != (roomLimits{rooms: 3, playerRooms: 2}) {
		t.Errorf("rule above the server: %+v", got)
	}
	if got := s.limitsIn(r, "B"); got != (roomLimits{rooms: 2, playerRooms: 1}) {
		t.Errorf("rule below the server: %+v", got)
	}
	s.maxPlayerRooms = 0
	if got := s.limitsIn(r, "A"); got.playerRooms != 10 {
		t.Errorf("server per-player 0: %+v", got)
	}
	if got := s.limitsIn(r, "C"); got != (roomLimits{}) {
		t.Errorf("no rule, server 0: %+v", got)
	}
	if got := s.limitsIn(nil, "A"); got != (roomLimits{}) {
		t.Errorf("no file, server 0: %+v", got)
	}
}

// With -max-player-rooms 0 a title's max_player_rooms still applies, through the protocol.
func TestTitleLimitsGlobalZero(t *testing.T) {
	s, addr := startServer(t)
	s.mu.Lock()
	s.maxPlayerRooms = 0
	s.mu.Unlock()
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_player_rooms":2}}}`)
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleB, "bob", 3659)
	wantRoom(t, createSized(a, 4), "room 1")
	wantRoom(t, createSized(a, 4), "room 2")
	wantLimit(t, createSized(a, 4), "room 3")
	for i := 0; i < 9; i++ { // the other title has no per-player limit; the server-wide 10 rooms is the end
		if i < 8 {
			wantRoom(t, createSized(b, 4), "other title")
		} else {
			wantLimit(t, createSized(b, 4), "server-wide -max-rooms")
		}
	}
}

// A reload that lowers a limit closes no room; it only refuses the next create or join.
func TestTitleLimitsReloadLowersWithoutClosing(t *testing.T) {
	p := writeRules(t, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":5,"max_player_rooms":5}}}`)
	s, addr := startServer(t)
	r, err := loadTitleRules(p)
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleA, "bob", 3659)
	first := wantRoom(t, createSized(a, 4), "room 1")
	wantRoom(t, createSized(a, 4), "room 2")
	wantRoom(t, createSized(b, 4), "bob's room")
	rewriteRules(t, p, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":1,"max_player_rooms":1}}}`)
	if err := s.reloadTitleRules(p); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	open := len(s.rooms)
	s.mu.Unlock()
	if open != 3 {
		t.Fatalf("%d rooms after the reload, want 3", open) // above the new max_rooms 1: nothing is closed
	}
	wantLimit(t, createSized(b, 4), "create after the reload")
	// alice is in 2 rooms, over the new per-player limit; she stays in them, and a member asking again is answered.
	if x := joinID(a, first); x.rt != msgRoomJoined {
		t.Fatalf("member re-join: 0x%02X", x.rt)
	}
	wantLimit(t, joinID(b, first), "join after the reload")
	rewriteRules(t, p, `{"version":1}`)
	if err := s.reloadTitleRules(p); err != nil {
		t.Fatal(err)
	}
	wantRoom(t, joinID(b, first), "join after the rule is removed")
	checkTitleRooms(t, s)
}

func rewriteRules(t *testing.T, p, body string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Without a rules file the limits are the server's own: -max-rooms across titles, -max-player-rooms, any room size.
func TestTitleLimitsNoFileIsToday(t *testing.T) {
	s, addr := startServer(t) // -max-rooms 10, -max-player-rooms 8
	a, b := dial(t, addr, titleA, "alice", 3658), dial(t, addr, titleB, "bob", 3659)
	wantRoom(t, createSized(a, 255), "room of 255")
	for i := 1; i < 8; i++ {
		wantRoom(t, createSized(a, 4), "alice's rooms")
	}
	wantLimit(t, createSized(a, 4), "past -max-player-rooms")
	wantRoom(t, createSized(b, 4), "bob 1")
	wantRoom(t, createSized(b, 4), "bob 2")
	wantLimit(t, createSized(b, 4), "past -max-rooms")
	s.mu.Lock()
	l := s.limitsFor(titleA)
	s.mu.Unlock()
	if l != (roomLimits{playerRooms: 8}) {
		t.Fatalf("limits without a file: %+v", l)
	}
	checkTitleRooms(t, s)
}

// The per-title counts equal a recount after creates, joins, leaves, a kick, disconnects and refusals.
func TestTitleRoomCountConsistency(t *testing.T) {
	s, addr := startServer(t)
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":3}}}`)
	a1, a2 := dial(t, addr, titleA, "a1", 3658), dial(t, addr, titleA, "a2", 3659)
	b1, b2 := dial(t, addr, titleB, "b1", 3660), dial(t, addr, titleB, "b2", 3661)
	ra := wantRoom(t, createSized(a1, 4), "a room 1")
	wantRoom(t, createSized(a1, 4), "a room 2")
	wantRoom(t, joinID(a2, ra), "a2 joins")
	rb := wantRoom(t, createSized(b1, 4), "b room 1")
	wantRoom(t, joinID(b2, rb), "b2 joins")
	wantRoom(t, createSized(b2, 4), "b room 2")
	checkTitleRooms(t, s)
	leaveID(a1, ra) // a2 stays: the room stays open
	checkTitleRooms(t, s)
	wantRoom(t, createSized(a2, 4), "a room 3")
	wantLimit(t, createSized(a2, 4), "a room 4")
	kick := &writer{}
	kick.u64(rb)
	kick.u16(2) // b2 is member 2 of b's room
	if x := call(b1, msgKickMember, kick.b); x.rt != msgOK {
		t.Fatalf("kick: 0x%02X", x.rt)
	}
	checkTitleRooms(t, s)
	b1.conn.Close() // closes b room 1, b2's own room stays
	a2.conn.Close() // closes a room 1 (a2 was its last member) and a room 3
	waitRooms(t, s, 2)
	checkTitleRooms(t, s)
	s.mu.Lock()
	na, nb := s.titleRooms[titleA], s.titleRooms[titleB]
	s.mu.Unlock()
	if na != 1 || nb != 1 {
		t.Fatalf("counts a %d b %d, want 1 and 1", na, nb)
	}
	wantRoom(t, createSized(a1, 4), "a room after the frees")
	checkTitleRooms(t, s)
}

// -max-rooms 0 is not "no limit": it refuses every create, and a title's max_rooms does not undo that.
func TestTitleLimitsMaxRoomsZeroRefusesAll(t *testing.T) {
	s, addr := startServer(t)
	s.mu.Lock()
	s.maxRooms = 0
	s.mu.Unlock()
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_rooms":5}}}`)
	a := dial(t, addr, titleA, "alice", 3658)
	wantLimit(t, createSized(a, 4), "-max-rooms 0 with a title max_rooms")
	checkTitleRooms(t, s)
}

// /api/stats names the rule fields that are only shown, and sends none of the title_rules fields without a file.
func TestStatsTitleRulesShownOnly(t *testing.T) {
	s := NewServer(10, false)
	_, m := statsOf(t, s)
	lim := m["limits"].(map[string]any)
	for _, k := range []string{"title_rules_state", "title_rules", "title_rules_shown_only"} {
		if _, ok := lim[k]; ok {
			t.Errorf("without a rules file %s is sent: %v", k, lim[k])
		}
	}
	setRules(t, s, `{"version":1,"titles":{"`+titleA+`":{"max_players":4}}}`)
	_, m = statsOf(t, s)
	shown, ok := m["limits"].(map[string]any)["title_rules_shown_only"].([]any)
	if !ok || len(shown) != 1 || shown[0] != "max_players" {
		t.Fatalf("title_rules_shown_only: %v", m["limits"])
	}
}
