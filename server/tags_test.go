package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sp00nznet/psnr/server/store"
)

var tagPattern = regexp.MustCompile(`^[0-9a-f]{4}$`)

// failingReader is a random source that has run dry.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no randomness") }

func TestDisplayTagFormat(t *testing.T) {
	for range 64 {
		if tag := newDisplayTag(nil); !tagPattern.MatchString(tag) {
			t.Fatalf("tag %q is not 4 lowercase hex characters", tag)
		}
	}
	if tag := newDisplayTag(bytes.NewReader([]byte{0xbe, 0xef})); tag != "beef" {
		t.Errorf("tag from bytes be ef: got %q, want beef", tag)
	}
	if tag := newDisplayTag(failingReader{}); tag != "" {
		t.Errorf("a failed read gave %q, want no tag", tag)
	}
	if tag := newDisplayTag(bytes.NewReader([]byte{0xbe})); tag != "" {
		t.Errorf("a short read gave %q, want no tag", tag)
	}
}

// roomStats reads /api/stats from h and returns its rooms.
func roomStats(t *testing.T, h http.Handler) []roomJSON {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/stats: %d", rec.Code)
	}
	var st statsJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	return st.Rooms
}

// joinRoom has p join room and checks the reply.
func joinRoom(t *testing.T, c *tc, room uint64) {
	t.Helper()
	w := &writer{}
	w.u64(room)
	w.blob(nil)
	if rt, _ := c.call(msgJoinRoom, w.b); rt != msgRoomJoined {
		t.Fatalf("join: 0x%02X", rt)
	}
}

// Every tag is read from the server's random source when the connection becomes a player: two players from one address get
// the tags the source gives, in order, and nothing about the address goes in.
func TestDisplayTagComesFromRandomSourceNotAddress(t *testing.T) {
	s, addr := startTCPUDPWith(t, func(s *Server) { s.tagRand = bytes.NewReader([]byte{0x0a, 0x1b, 0xc2, 0xd3}) })
	a, b := join(t, addr, "alice"), join(t, addr, "bob")
	meet(t, a, b)
	rooms := roomStats(t, s.HTTP())
	if len(rooms) != 1 || strings.Join(rooms[0].Members, ",") != "alice,bob" || strings.Join(rooms[0].Tags, ",") != "0a1b,c2d3" ||
		fmt.Sprint(rooms[0].SignedIn) != "[false false]" {
		t.Fatalf("rooms %+v, want alice 0a1b and bob c2d3, neither signed in", rooms)
	}

	// crypto/rand: eight players from the same address do not all share one tag (the chance that they would is 2^-112).
	s, addr = startTCPUDP(t)
	body := createBody(nil)
	body[0] = 8 // max players
	rt, r := join(t, addr, "p0").c.call(msgCreateRoom, body)
	if rt != msgRoomJoined {
		t.Fatalf("create: 0x%02X", rt)
	}
	room := r.u64()
	for i := 1; i < 8; i++ {
		joinRoom(t, join(t, addr, fmt.Sprintf("p%d", i)).c, room)
	}
	rooms = roomStats(t, s.HTTP())
	if len(rooms) != 1 || len(rooms[0].Tags) != 8 {
		t.Fatalf("rooms %+v, want one room of 8", rooms)
	}
	seen := map[string]bool{}
	for _, tag := range rooms[0].Tags {
		if !tagPattern.MatchString(tag) {
			t.Fatalf("tag %q is not 4 lowercase hex characters", tag)
		}
		seen[tag] = true
	}
	if len(seen) < 2 {
		t.Fatalf("eight players from one address all have the tag %v", rooms[0].Tags)
	}
}

// A player with an accepted pass gets the signed-in mark and no tag, in /api/stats and in /api/rooms; one without keeps its
// tag. Both registration paths draw a tag: HELLO, and AUTH under -require-pass connect.
func TestDisplayTagSignedInPlayerHasMarkNotTag(t *testing.T) {
	p := newPassTool(t)
	for _, connect := range []bool{false, true} {
		t.Run(fmt.Sprintf("connect=%v", connect), func(t *testing.T) {
			src := bytes.NewReader([]byte{0x11, 0x11, 0x22, 0x22})
			setup := func(s *Server) { s.tagRand, s.publicRooms = src, true }
			var s *Server
			var addr string
			var a, b player
			if connect {
				s, addr = startConnectServer(t, p, false, setup)
				a, b = player{c: dialRaw(t, addr)}, player{c: dialRaw(t, addr)}
				for i, c := range []*tc{a.c, b.c} {
					helloParked(t, c, []string{"alice", "bob"}[i])
					sub := fmt.Sprintf("github:%d", i+1)
					if rt, code := c.auth(p.pass(connectClaims(time.Now(), sub))); rt != msgOK {
						t.Fatalf("auth %s: 0x%02X %d", sub, rt, code)
					}
				}
			} else {
				s, addr = startPassServer(t, p, false, setup)
				a, b = join(t, addr, "alice"), join(t, addr, "bob")
				if rt, code := a.c.auth(p.good(time.Now())); rt != msgOK {
					t.Fatalf("auth: 0x%02X %d", rt, code)
				}
			}
			meet(t, a, b)
			want := `["",""]|[true,true]`
			if !connect {
				want = `["","2222"]|[true,false]` // alice signed in after HELLO drew 1111; bob drew 2222
			}
			stats := roomStats(t, s.HTTP())
			if len(stats) != 1 {
				t.Fatalf("rooms %+v", stats)
			}
			tags, _ := json.Marshal(stats[0].Tags)
			signed, _ := json.Marshal(stats[0].SignedIn)
			if got := string(tags) + "|" + string(signed); got != want {
				t.Errorf("/api/stats tags|signed_in = %s, want %s", got, want)
			}
			rec := httptest.NewRecorder()
			s.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/rooms", nil))
			var feed struct {
				Rooms []map[string]json.RawMessage `json:"rooms"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil || len(feed.Rooms) != 1 {
				t.Fatalf("/api/rooms %s: %v", rec.Body, err)
			}
			if got := string(feed.Rooms[0]["tags"]) + "|" + string(feed.Rooms[0]["signed_in"]); got != want {
				t.Errorf("/api/rooms tags|signed_in = %s, want %s", got, want)
			}
		})
	}
}

// helloParked sends HELLO on a connect-mode server, which parks it until AUTH.
func helloParked(t *testing.T, c *tc, name string) {
	t.Helper()
	if rt, _ := hello(c, "NPWR00001_00", name); rt != msgHelloAck {
		t.Fatalf("hello: 0x%02X", rt)
	}
}

// A pass that has run out (past the 60 s clock skew) no longer earns the mark. Outside connect mode the player shows its tag
// again; under -require-pass connect the server closes the connection at that point (tested in pass_connect_test.go).
func TestDisplayTagMarkEndsWithThePass(t *testing.T) {
	now := time.Unix(10_000, 0)
	c := &client{tag: "a3f9", sub: "github:1", passScopes: 1, passExp: now.Unix() + 10}
	if tag, signed := memberTag(c, now); tag != "" || !signed {
		t.Errorf("live pass: %q %v, want no tag and signed in", tag, signed)
	}
	if tag, signed := memberTag(c, now.Add((10+passSkew-1)*time.Second)); tag != "" || !signed {
		t.Errorf("inside the skew: %q %v, want no tag and signed in", tag, signed)
	}
	if tag, signed := memberTag(c, now.Add((10+passSkew)*time.Second)); tag != "a3f9" || signed {
		t.Errorf("expired pass: %q %v, want the tag back", tag, signed)
	}
	if tag, signed := memberTag(&client{tag: "a3f9"}, now); tag != "a3f9" || signed {
		t.Errorf("no pass: %q %v", tag, signed)
	}
	// A reload that takes the pass's signing key out of the key file clears its scopes and keeps the connection: the pass
	// no longer counts, so the mark goes and the tag shows again.
	c.passScopes = 0
	if tag, signed := memberTag(c, now); tag != "a3f9" || signed {
		t.Errorf("pass whose key was removed: %q %v, want the tag back", tag, signed)
	}
}

// The status page shows the tag or the mark after each name, in the server-rendered table.
func TestStatusPageShowsTagsAndMarks(t *testing.T) {
	s := NewServer(10, false)
	now := time.Now()
	alice := &client{onlineID: "alice", commID: "NPWR00001_00", tag: "a3f9"}
	bob := &client{onlineID: "bob", commID: "NPWR00001_00", tag: "0c4d", sub: "github:7", passScopes: 1, passExp: now.Add(time.Hour).Unix()}
	s.clients[1], s.clients[2] = alice, bob
	s.rooms[3] = &room{id: 3, commID: "NPWR00001_00", max: 4, members: []*member{{c: alice}, {c: bob}}, created: now}
	rec := httptest.NewRecorder()
	s.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	page := rec.Body.String()
	if !strings.Contains(page, `<span class="member">alice <span class="tag">·a3f9</span></span>, <span class="member">bob <span class="mark">✓</span></span>`) ||
		strings.Contains(page, "0c4d") {
		t.Fatalf("page does not show alice ·a3f9 and bob ✓ (without bob's tag):\n%s", page)
	}
}

// recordConn keeps every byte the server sends to a game connection.
type recordConn struct {
	net.Conn
	mu  sync.Mutex
	got bytes.Buffer
}

func (r *recordConn) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	r.mu.Lock()
	r.got.Write(p[:n])
	r.mu.Unlock()
	return n, err
}

func (r *recordConn) bytes() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return bytes.Clone(r.got.Bytes())
}

// Tags are for the status views only: across HELLO, room create, search, join, the member pushes, caps and leave, no byte
// sent to a game carries one, and the log never holds one at the most talkative level, in either format.
func TestDisplayTagNeverOnWireOrInLog(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			buf := &syncBuf{}
			s, addr := startTCPUDPWith(t, func(s *Server) {
				s.tagRand = bytes.NewReader([]byte{0xbe, 0xef, 0xca, 0xfe})
				s.publicRooms = true
				s.log = newLogger(buf, slog.LevelDebug, format)
			})
			var recs []*recordConn
			dialRec := func(name string, port uint16) *tc {
				conn, err := net.Dial("tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				rc := &recordConn{Conn: conn}
				recs = append(recs, rc)
				return helloConn(t, rc, "NPWR00001_00", name, port)
			}
			a, b := dialRec("alice", 3658), dialRec("bob", 3659)
			room := roomOf(t, a)
			w := &writer{}
			w.u16(0)
			w.u16(10)
			if rt, _ := b.call(msgSearchRooms, w.b); rt != msgRoomList {
				t.Fatalf("search: 0x%02X", rt)
			}
			joinRoom(t, b, room)
			a.next(msgMemberJoined)
			if rt, _ := b.call(msgGetCaps, nil); rt != msgCaps {
				t.Fatalf("caps: 0x%02X", rt)
			}
			rooms := roomStats(t, s.HTTP())
			if len(rooms) != 1 || strings.Join(rooms[0].Tags, ",") != "beef,cafe" {
				t.Fatalf("the test's tags are not in use: %+v", rooms)
			}
			for _, path := range []string{"/", "/api/rooms"} {
				s.HTTP().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
			}
			w = &writer{}
			w.u64(room)
			if rt, _ := b.call(msgLeaveRoom, w.b); rt != msgOK {
				t.Fatalf("leave: 0x%02X", rt)
			}
			a.next(msgMemberLeft)
			a.conn.Close()
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(buf.String(), "disconnected") {
				if time.Now().After(deadline) {
					t.Fatalf("no disconnect logged:\n%s", buf.String())
				}
				time.Sleep(10 * time.Millisecond)
			}

			for i, rc := range recs {
				got := rc.bytes()
				if !bytes.Contains(got, []byte("alice")) {
					t.Fatalf("connection %d recorded nothing useful: %q", i, got)
				}
				for _, tag := range []string{"beef", "cafe"} {
					if bytes.Contains(got, []byte(tag)) {
						t.Errorf("connection %d was sent the tag %s: %q", i, tag, got)
					}
				}
			}
			out := buf.String()
			if !strings.Contains(out, "room joined") {
				t.Fatalf("the log is missing the events this test relies on:\n%s", out)
			}
			for _, tag := range []string{"beef", "cafe"} {
				if strings.Contains(out, tag) {
					t.Errorf("tag %s in the log:\n%s", tag, out)
				}
			}
		})
	}
}

// nameAttacks are hostile player names with how every view shows them, read from server/testdata/hostile_names.json, the one
// list the server, the app's terminal and the JavaScript tests share: only ASCII letters, digits, "-" and "_" are kept, and
// every other character and each invalid UTF-8 byte shows as one "?".
var nameAttacks = loadNameAttacks("testdata/hostile_names.json")

func loadNameAttacks(path string) []struct{ name, shown string } {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var file struct {
		Names []struct {
			Hex   string `json:"name_hex"`
			Shown string `json:"shown"`
		} `json:"names"`
	}
	if err := json.Unmarshal(b, &file); err != nil || len(file.Names) == 0 {
		panic(fmt.Sprint("hostile names: ", err))
	}
	var out []struct{ name, shown string }
	for _, n := range file.Names {
		name, err := hex.DecodeString(n.Hex)
		if err != nil {
			panic(err)
		}
		out = append(out, struct{ name, shown string }{string(name), n.Shown})
	}
	return out
}

func TestDisplayNameRule(t *testing.T) {
	for _, c := range nameAttacks {
		if got := displayName(c.name); got != c.shown {
			t.Errorf("displayName(%q) = %q, want %q", c.name, got, c.shown)
		}
	}
}

// A name cannot forge a mark, a tag, a separator or reorder its neighbours on the status page, while the JSON keeps it as sent.
func TestStatusPageNamesCannotForgeMarks(t *testing.T) {
	s := NewServer(10, false)
	now := time.Now()
	room := &room{id: 3, commID: "NPWR00001_00", max: 32, created: now}
	for i, c := range nameAttacks {
		cl := &client{onlineID: c.name, commID: "NPWR00001_00", tag: fmt.Sprintf("%04x", i)}
		s.clients[uint32(i+1)] = cl
		room.members = append(room.members, &member{c: cl})
	}
	s.rooms[3] = room
	rec := httptest.NewRecorder()
	s.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	table := roomsTable(rec.Body.String())
	for i, c := range nameAttacks {
		want := fmt.Sprintf(`<span class="member">%s <span class="tag">·%04x</span></span>`, c.shown, i)
		if !strings.Contains(table, want) {
			t.Errorf("name %q: page lacks %s:\n%s", c.name, want, table)
		}
	}
	if strings.Count(table, "✓") != 0 || strings.Count(table, `, <span class="member">`) != len(nameAttacks)-1 ||
		strings.ContainsAny(table, "\u202E\u200B\u2066\u2028\u201A\u0387\u221Aשé") {
		t.Errorf("a name forged a mark or a separator, or kept a character outside the allow list:\n%s", table)
	}
	stats := roomStats(t, s.HTTP())
	if len(stats) != 1 || stats[0].Members[0] != nameAttacks[0].name || stats[0].Members[3] != nameAttacks[3].name {
		t.Errorf("JSON changed the names: %+v", stats)
	}
}

// Leaderboard leaders are shown by the same rule on the status page; /api/stats keeps the name.
func TestStatusPageLeaderNamesUseTheRule(t *testing.T) {
	s := NewServer(10, false)
	ctx, cancel := storeCtx()
	defer cancel()
	for i, c := range nameAttacks {
		if _, err := s.scores.Put(ctx, store.Key{Title: "NPWR00001_00", Board: uint32(i + 1)}, false, store.Entry{OnlineID: c.name, Score: 7, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	s.HTTP().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	page := rec.Body.String()
	boards := page[strings.Index(page, `id="boards-body"`):]
	boards = boards[:strings.Index(boards, "</tbody>")]
	for _, c := range nameAttacks {
		if want := "<td>" + c.shown + ` <span class="score">(7)</span>`; !strings.Contains(boards, want) {
			t.Errorf("leader %q: board table lacks %s", c.name, want)
		}
	}
	if strings.ContainsAny(boards, "✓,·\u202E") {
		t.Errorf("a leader name kept a character outside the allow list:\n%s", boards)
	}
	if st := s.statusSnapshot(); len(st.Boards) != len(nameAttacks) || st.Boards[0].Leader != nameAttacks[0].name {
		t.Errorf("/api/stats changed the leader names: %+v", st.Boards)
	}
}
