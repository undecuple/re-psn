package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// httptestGet returns the body of a GET on s's status listener.
func httptestGet(t *testing.T, s *Server, path string) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d", path, w.Code)
	}
	return w.Body.Bytes()
}

// compatBody is SET_COMPAT_KEY's request: key blob.
func compatBody(key string) []byte {
	w := &writer{}
	w.blob([]byte(key))
	return w.b
}

// setCompat sends SET_COMPAT_KEY and returns the reply type and, for an ERROR, its code.
func setCompat(c *tc, key string) (byte, uint32) {
	rt, r := c.call(msgSetCompatKey, compatBody(key))
	if rt == msgError {
		return rt, r.u32()
	}
	return rt, 0
}

func mustSetCompat(t *testing.T, c *tc, key string) {
	t.Helper()
	if rt, code := setCompat(c, key); rt != msgOK {
		t.Fatalf("SET_COMPAT_KEY %q: reply 0x%02X code %d, want OK", key, rt, code)
	}
}

// searchIDs returns the total and the room ids of one SEARCH_ROOMS page.
func searchIDs(t *testing.T, c *tc) (int, []uint64) {
	t.Helper()
	rt, r := c.call(msgSearchRooms, searchBody(0, 100))
	if rt != msgRoomList {
		t.Fatalf("search: got 0x%02X", rt)
	}
	total, count := int(r.u16()), int(r.u16())
	var ids []uint64
	for i := 0; i < count; i++ {
		ids = append(ids, r.u64())
		r.str(16)
		r.u8()
		r.u8()
		r.u32()
		r.blob()
	}
	if r.err != nil || len(r.b) != 0 {
		t.Fatalf("ROOM_LIST: err %v, %d bytes left", r.err, len(r.b))
	}
	return total, ids
}

func wantJoinErr(t *testing.T, c *tc, room uint64, code uint32) {
	t.Helper()
	rt, r := c.call(msgJoinRoom, capJoinBody(room, nil))
	if rt != msgError {
		t.Fatalf("join room %d: got 0x%02X, want ERROR %d", room, rt, code)
	}
	if got := r.u32(); got != code {
		t.Fatalf("join room %d: ERROR %d, want %d", room, got, code)
	}
}

func TestCompatKeyCapBit(t *testing.T) {
	_, addr := capServer(t)
	a := dial(t, addr, "NPWR00001_00", "alice", 3658)
	rt, r := a.call(msgGetCaps, nil)
	if rt != msgCaps || r.u32()&capCompatKey == 0 {
		t.Fatalf("GET_CAPS: reply 0x%02X, want CAPS with bit 8 (0x100) set", rt)
	}
}

// A modded player and a vanilla player of one title each host a room. Each kind sees only its own kind's rooms in
// SEARCH_ROOMS, with total counting only those, and a join across kinds, or between two different keys, is ERROR 11.
func TestCompatKeySearchAndJoin(t *testing.T) {
	_, addr := capServer(t)
	const key = "b1c2-0123456789abcdef"
	modHost := dial(t, addr, "NPWR00001_00", "modhost", 3658)
	vanHost := dial(t, addr, "NPWR00001_00", "vanhost", 3659)
	modGuest := dial(t, addr, "NPWR00001_00", "modguest", 3660)
	vanGuest := dial(t, addr, "NPWR00001_00", "vanguest", 3661)
	other := dial(t, addr, "NPWR00001_00", "othermod", 3662)
	mustSetCompat(t, modHost, key)
	mustSetCompat(t, modGuest, key)
	mustSetCompat(t, other, "b2-ffff")

	modRoom := capCreate(t, modHost, 4, nil, nil, nil)
	vanRoom := capCreate(t, vanHost, 4, nil, nil, nil)

	if total, ids := searchIDs(t, modGuest); total != 1 || len(ids) != 1 || ids[0] != modRoom {
		t.Fatalf("keyed search: total %d ids %v, want only room %d", total, ids, modRoom)
	}
	if total, ids := searchIDs(t, vanGuest); total != 1 || len(ids) != 1 || ids[0] != vanRoom {
		t.Fatalf("search without a key: total %d ids %v, want only room %d", total, ids, vanRoom)
	}
	if total, ids := searchIDs(t, other); total != 0 || len(ids) != 0 {
		t.Fatalf("search with another key: total %d ids %v, want none", total, ids)
	}

	wantJoinErr(t, vanGuest, modRoom, errIncompatible)
	wantJoinErr(t, modGuest, vanRoom, errIncompatible)
	wantJoinErr(t, other, modRoom, errIncompatible)
	if rt, _ := modGuest.call(msgJoinRoom, capJoinBody(modRoom, nil)); rt != msgRoomJoined {
		t.Fatalf("join with the same key: got 0x%02X", rt)
	}
	if rt, _ := vanGuest.call(msgJoinRoom, capJoinBody(vanRoom, nil)); rt != msgRoomJoined {
		t.Fatalf("join without a key: got 0x%02X", rt)
	}
	// A refused join told the members nothing: the host's next push is the one about modGuest.
	if r := modHost.next(msgMemberJoined); r.u64() != modRoom {
		t.Fatalf("MEMBER_JOINED for the wrong room")
	}
	if len(modHost.pushes) != 0 {
		t.Fatalf("modded host got %d more pushes, want none", len(modHost.pushes))
	}
}

// ERROR 11 comes before ERROR 3: a full room with another key says that the key differs, since waiting would not help.
func TestCompatKeyBeforeRoomFull(t *testing.T) {
	_, addr := capServer(t)
	host := dial(t, addr, "NPWR00001_00", "alice", 3658)
	mustSetCompat(t, host, "k1")
	room := capCreate(t, host, 1, nil, nil, nil)
	wantJoinErr(t, dial(t, addr, "NPWR00001_00", "bob", 3659), room, errIncompatible)
	same := dial(t, addr, "NPWR00001_00", "carol", 3660)
	mustSetCompat(t, same, "k1")
	wantJoinErr(t, same, room, errRoomFull)
}

// JOIN_BY_CODE with the right code into a room with another key is ERROR 11, and does not count as a wrong code.
func TestCompatKeyJoinByCode(t *testing.T) {
	_, addr := capServer(t)
	host := dial(t, addr, "NPWR00001_00", "alice", 3658)
	mustSetCompat(t, host, "mods-a")
	room := capCreate(t, host, 4, nil, nil, nil)
	w := &writer{}
	w.u64(room)
	w.u8(accessCode)
	rt, r := host.call(msgSetRoomAccess, w.b)
	if rt != msgRoomAccess || r.u8() != accessCode {
		t.Fatalf("set room access: got 0x%02X", rt)
	}
	code := r.str(codeLen)
	byCode := func() []byte {
		w := &writer{}
		w.str(code, codeLen)
		w.blob(nil)
		return w.b
	}
	guest := dial(t, addr, "NPWR00001_00", "bob", 3659)
	for i := 0; i < maxCodeMisses+1; i++ { // more than the miss limit: the connection must stay open
		rt, r := guest.call(msgJoinByCode, byCode())
		if rt != msgError || r.u32() != errIncompatible {
			t.Fatalf("join by code %d without the key: got 0x%02X, want ERROR 11", i, rt)
		}
	}
	mod := dial(t, addr, "NPWR00001_00", "carol", 3660)
	mustSetCompat(t, mod, "mods-a")
	if rt, _ := mod.call(msgJoinByCode, byCode()); rt != msgRoomJoined {
		t.Fatalf("join by code with the key: got 0x%02X", rt)
	}
}

func TestCompatKeyBounds(t *testing.T) {
	_, addr := capServer(t)
	a := dial(t, addr, "NPWR00001_00", "alice", 3658)
	for name, key := range map[string]string{
		"empty":      "",
		"too long":   strings.Repeat("k", maxCompatKey+1),
		"space":      "build 1",
		"control":    "build\x01",
		"delete":     "build\x7f",
		"high bit":   "build\xc3\xa9",
		"nul inside": "ab\x00cd",
	} {
		if rt, code := setCompat(a, key); rt != msgError || code != errBadRequest {
			t.Errorf("%s: reply 0x%02X code %d, want ERROR 1", name, rt, code)
		}
	}
	if rt, r := a.call(msgSetCompatKey, []byte{0}); rt != msgError || r.u32() != errBadRequest {
		t.Errorf("short body: got 0x%02X, want ERROR 1", rt)
	}
	if rt, r := a.call(msgSetCompatKey, []byte{0, 5, 'a'}); rt != msgError || r.u32() != errBadRequest {
		t.Errorf("blob longer than the body: got 0x%02X, want ERROR 1", rt)
	}
	long := strings.Repeat("~", maxCompatKey)
	mustSetCompat(t, a, long) // 64 bytes, the largest
	mustSetCompat(t, a, long) // the same key again changes nothing
	if rt, code := setCompat(a, "other"); rt != msgError || code != errBadRequest {
		t.Errorf("a second, different key: reply 0x%02X code %d, want ERROR 1", rt, code)
	}
	// The key stays the first one: a room a creates carries it.
	room := capCreate(t, a, 4, nil, nil, nil)
	b := dial(t, addr, "NPWR00001_00", "bob", 3659)
	mustSetCompat(t, b, long)
	if rt, _ := b.call(msgJoinRoom, capJoinBody(room, nil)); rt != msgRoomJoined {
		t.Fatalf("join with the first key: got 0x%02X", rt)
	}

	// A first key after the player is already in a room is refused: the room it is in has no key.
	c := dial(t, addr, "NPWR00001_00", "carol", 3660)
	capCreate(t, c, 4, nil, nil, nil)
	if rt, code := setCompat(c, "late"); rt != msgError || code != errBadRequest {
		t.Errorf("first key while in a room: reply 0x%02X code %d, want ERROR 1", rt, code)
	}
}

// An old client never sends SET_COMPAT_KEY: it finds, creates and joins rooms as before, and trailing bytes after a
// SEARCH_ROOMS body are still ignored rather than read as a key.
func TestCompatKeyOldClientUnchanged(t *testing.T) {
	_, addr := capServer(t)
	a := dial(t, addr, "NPWR00001_00", "alice", 3658)
	b := dial(t, addr, "NPWR00001_00", "bob", 3659)
	room := capCreate(t, a, 4, nil, nil, nil)
	rt, r := b.call(msgSearchRooms, append(searchBody(0, 10), compatBody("k")...))
	if rt != msgRoomList || r.u16() != 1 {
		t.Fatalf("search with trailing bytes: got 0x%02X", rt)
	}
	if rt, _ := b.call(msgJoinRoom, capJoinBody(room, nil)); rt != msgRoomJoined {
		t.Fatalf("join: got 0x%02X", rt)
	}
}

// The key is shown in /api/stats and /api/rooms as compat_key, and as its first 8 bytes on the status page.
func TestCompatKeyStatus(t *testing.T) {
	s := NewServer(10, false)
	s.publicRooms = true
	a := &client{onlineID: "alice", commID: "NPWR00001_00"}
	b := &client{onlineID: "bob", commID: "NPWR00001_00"}
	s.clients[1], s.clients[2] = a, b
	s.rooms[1] = &room{id: 1, commID: a.commID, max: 4, members: []*member{{c: a}}, compatKey: "0123456789abcdef"}
	s.rooms[2] = &room{id: 2, commID: b.commID, max: 4, members: []*member{{c: b}}}
	st := s.snapshot()
	keys := map[uint64]string{}
	for _, r := range st.Rooms {
		keys[r.ID] = r.Compat
	}
	if keys[1] != "0123456789abcdef" || keys[2] != "" {
		t.Fatalf("/api/stats compat keys %v", keys)
	}
	w := httptestGet(t, s, "/api/rooms")
	if !bytes.Contains(w, []byte(`"compat_key":"0123456789abcdef"`)) || !bytes.Contains(w, []byte(`"compat_key":""`)) {
		t.Fatalf("/api/rooms: %s", w)
	}
	page := httptestGet(t, s, "/")
	if !bytes.Contains(page, []byte("· build 01234567<")) || bytes.Contains(page, []byte("89abcdef")) {
		t.Fatalf("status page does not show the short key")
	}
}
