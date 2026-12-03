package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func moderationToken(t *testing.T) string {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func moderationFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bans")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func startModeration(t *testing.T, banPath string, tweak ...func(*adminServer)) (*adminServer, string) {
	t.Helper()
	token := moderationToken(t)
	a, _, _, _ := startAdmin(t, func(c *adminConfig) {
		c.WriteTokenFile = writeToken(t, token)
		c.BanFile = banPath
	}, tweak...)
	return a, token
}

func moderationRequest(t *testing.T, a *adminServer, method, path, token, body string, want int) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = a.Addr()
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	a.hs.Handler.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: status %d, want %d", method, path, w.Code, want)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("%s %s: Cache-Control %q", method, path, got)
	}
	return w.Body.String()
}

func readModerationState(t *testing.T, a *adminServer) adminState {
	t.Helper()
	body := moderationRequest(t, a, http.MethodGet, "/admin/v1/state", testAdminToken, "", http.StatusOK)
	var state adminState
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func startModeratedGame(t *testing.T, a *adminServer) string {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: a.ln.Addr().(*net.TCPAddr).IP})
	if err != nil {
		t.Fatal(err)
	}
	go a.s.Serve(ln)
	t.Cleanup(func() {
		ln.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := a.s.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return ln.Addr().String()
}

func TestModerationKick(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	addr := startModeratedGame(t, a)
	host := dialRaw(t, addr)
	id, _, _ := helloAck(t, host, "host")
	guest := dial(t, addr, "NPWR00001_00", "guest", 0)
	other := dial(t, addr, "NPWR00001_00", "other", 0)
	create := &writer{}
	create.u8(2)
	create.u32(0)
	create.blob(nil)
	create.blob(nil)
	create.blob(nil)
	rt, r := host.call(msgCreateRoom, create.b)
	if rt != msgRoomJoined {
		t.Fatalf("host create: reply %d", rt)
	}
	roomID, memberID := r.u64(), r.u16()
	if rt, _ := other.call(msgCreateRoom, create.b); rt != msgRoomJoined {
		t.Fatalf("other create: reply %d", rt)
	}
	join := &writer{}
	join.u64(roomID)
	join.blob(nil)
	if rt, _ := guest.call(msgJoinRoom, join.b); rt != msgRoomJoined {
		t.Fatalf("join: reply %d", rt)
	}

	body := fmt.Sprintf(`{"user_id":%d}`, id)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", token, body, http.StatusNoContent)
	left := guest.next(msgMemberLeft)
	if left.u64() != roomID || left.u16() != memberID || left.u16() == memberID {
		t.Fatal("guest did not get the normal owner departure")
	}
	// The host can have a queued join push before the transport reaches EOF.
	host.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		if _, _, err := readPacket(host.conn); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("kicked connection stayed open")
			}
			break
		}
	}
	a.s.mu.Lock()
	roomCount := len(a.s.rooms)
	a.s.mu.Unlock()
	if roomCount != 2 {
		t.Fatalf("rooms after kick: %d, want 2", roomCount)
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", token, body, http.StatusNotFound)
	if state := readModerationState(t, a); state.Kicks == nil || *state.Kicks != 1 || state.Bans.Count != 0 {
		t.Fatal("unexpected kick or ban count")
	}
}

// banDirect bans addr as the ban action does, but without the API's refusal of loopback addresses, which every test
// connection comes from.
func banDirect(t *testing.T, a *adminServer, addr netip.Addr, seconds int64) {
	t.Helper()
	a.changeMu.Lock()
	defer a.changeMu.Unlock()
	a.s.mu.Lock()
	bans := map[banTarget]int64{}
	for k, v := range a.moderation.bans {
		bans[k] = v
	}
	a.s.mu.Unlock()
	bans[addressBan(addr)] = time.Now().Unix() + seconds
	if err := saveModerationBans(a.banPath, bans); err != nil {
		t.Fatal(err)
	}
	a.replaceModerationBans(bans)
}

func TestModerationBanAddress(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	addr := startModeratedGame(t, a)
	player := dial(t, addr, "NPWR00001_00", "player", 0)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"127.0.0.1"}`, http.StatusBadRequest)
	banDirect(t, a, connAddr(player.conn), defaultBanSeconds)
	if !closedWithin(player.conn, 2*time.Second) {
		t.Fatal("live connection stayed open")
	}
	if !closedWithin(dialRaw(t, addr).conn, 2*time.Second) {
		t.Fatal("new connection from banned address stayed open")
	}
}

func TestModerationBanSubject(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	p := newPassTool(t)
	a.s.pass.Store(p.cfg)
	addr := startModeratedGame(t, a)
	player := dial(t, addr, "NPWR00001_00", "player", 0)
	pass := p.good(time.Now())
	if rt, _ := player.auth(pass); rt != msgOK {
		t.Fatalf("valid sign-in: reply %d", rt)
	}
	sub := claims(time.Now())["sub"].(string)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token,
		fmt.Sprintf(`{"subject":%q}`, sub), http.StatusNoContent)
	if !closedWithin(player.conn, 2*time.Second) {
		t.Fatal("live subject stayed connected")
	}
	again := dial(t, addr, "NPWR00001_00", "returning", 0)
	if rt, code := again.auth(pass); rt != msgError || code != errPass {
		t.Fatalf("banned sign-in: reply %d, code %d", rt, code)
	}
	other := claims(time.Now())
	other["sub"] = sub + "4"
	if rt, _ := again.auth(p.pass(other)); rt != msgOK {
		t.Fatalf("other subject: reply %d", rt)
	}
}

func TestModerationExpiry(t *testing.T) {
	address := "2001:db8:1:2::a"
	now := time.Now()
	path := moderationFile(t, fmt.Sprintf("address %s/64 %d\n", "2001:db8:1:2::", now.Unix()-1))
	a, token := startModeration(t, path)
	if got := readModerationState(t, a).Bans.Count; got != 0 {
		t.Fatalf("expired ban count: %d", got)
	}
	for _, seconds := range []int{0, -1, maxBanSeconds + 1} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token,
			fmt.Sprintf(`{"address":%q,"expires_in_seconds":%d}`, address, seconds), http.StatusBadRequest)
	}
	before := time.Now().Unix()
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token,
		fmt.Sprintf(`{"address":%q}`, address), http.StatusNoContent)
	target := addressBan(netip.MustParseAddr(address))
	a.s.mu.Lock()
	expiry := a.moderation.bans[target]
	active := a.moderation.banned(target, expiry-1)
	atExpiry := a.moderation.banned(target, expiry)
	a.s.mu.Unlock()
	if expiry < before+defaultBanSeconds || expiry > time.Now().Unix()+defaultBanSeconds || !active || atExpiry {
		t.Fatal("default expiry or expiry boundary is wrong")
	}
}

func TestModerationPersistsAcrossRestart(t *testing.T) {
	path := moderationFile(t, "")
	a, _ := startModeration(t, path)
	banDirect(t, a, a.ln.Addr().(*net.TCPAddr).AddrPort().Addr(), defaultBanSeconds)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("ban file mode %o", info.Mode().Perm())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	next, _ := startModeration(t, path)
	if got := readModerationState(t, next).Bans.Count; got != 1 {
		t.Fatalf("ban count after restart: %d", got)
	}
	if !closedWithin(dialRaw(t, startModeratedGame(t, next)).conn, 2*time.Second) {
		t.Fatal("persisted ban did not block admission after restart")
	}
}

func TestModerationReloadOnSIGHUP(t *testing.T) {
	path := moderationFile(t, "")
	a, old := startModeration(t, path)
	addr := startModeratedGame(t, a)
	player := dial(t, addr, "NPWR00001_00", "player", 0)
	address := connAddr(player.conn).String()
	newToken := moderationToken(t)
	if err := os.WriteFile(a.writePath, []byte(newToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.reload(); err == nil {
		t.Fatal("malformed ban file accepted")
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", old, "{}", http.StatusBadRequest)
	record := fmt.Sprintf("address %s %d\n", address, time.Now().Unix()+defaultBanSeconds)
	if err := os.WriteFile(path, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	// Exercise the reload invoked by the SIGHUP loop in main.
	if err := a.reload(); err != nil {
		t.Fatal(err)
	}
	if !closedWithin(player.conn, 2*time.Second) || readModerationState(t, a).Bans.Count != 1 {
		t.Fatal("reloaded ban did not take effect")
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", old, "{}", http.StatusUnauthorized)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", newToken, "{}", http.StatusBadRequest)
}

func TestModerationWriteTokenSeparate(t *testing.T) {
	a, write := startModeration(t, moderationFile(t, ""))
	path := "/admin/v1/ban"
	body := `{"address":"2001:db8::1"}`
	moderationRequest(t, a, http.MethodPost, path, testAdminToken, body, http.StatusForbidden)
	moderationRequest(t, a, http.MethodGet, path, write, body, http.StatusForbidden)
	moderationRequest(t, a, http.MethodGet, "/admin/v1/state", write, "", http.StatusForbidden)
	moderationRequest(t, a, http.MethodPost, path, write, body+strings.Repeat(" ", adminBodyCap), http.StatusRequestEntityTooLarge)
	if got := readModerationState(t, a).Bans.Count; got != 0 {
		t.Fatalf("refused action changed ban count to %d", got)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(a.writePath, 0o640); err != nil {
			t.Fatal(err)
		}
		if err := a.reload(); err == nil {
			t.Fatal("write token with group access accepted")
		}
		if err := os.Chmod(a.writePath, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(a.writePath, []byte(testAdminToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.reload(); err == nil {
		t.Fatal("same read and write token accepted")
	}
	moderationRequest(t, a, http.MethodPost, path, write, body, http.StatusNoContent)
}

func TestModerationOffByDefault(t *testing.T) {
	a, _, _, _ := startAdmin(t, nil)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/kick", testAdminToken, `{"user_id":1}`, http.StatusForbidden)
	if state := readModerationState(t, a); state.ActionsEnabled || state.Kicks != nil || state.Bans.Count != 0 {
		t.Fatal("moderation is enabled by default")
	}
}

func TestModerationOperatorAuth(t *testing.T) {
	a, write := startModeration(t, moderationFile(t, ""))
	off, _, _, _ := startAdmin(t, nil)
	for _, ep := range []struct {
		path, method, body, wrongMethod string
		allowed, disabled               int
	}{
		{"/admin/v1/connections", http.MethodGet, "", http.MethodHead, http.StatusOK, http.StatusNotFound},
		{"/admin/v1/bans", http.MethodGet, "", http.MethodHead, http.StatusOK, http.StatusNotFound},
		{"/admin/v1/unban", http.MethodPost, `{"address":"192.0.2.7"}`, http.MethodGet, http.StatusNotFound, http.StatusForbidden},
	} {
		t.Run(ep.path, func(t *testing.T) {
			moderationRequest(t, a, ep.method, ep.path, "", ep.body, http.StatusUnauthorized)
			moderationRequest(t, a, ep.method, ep.path, testAdminToken, ep.body, http.StatusForbidden)
			moderationRequest(t, a, ep.method, ep.path, write, ep.body, ep.allowed)
			moderationRequest(t, a, ep.wrongMethod, ep.path, write, "", http.StatusMethodNotAllowed)
			moderationRequest(t, off, ep.method, ep.path, "", ep.body, http.StatusUnauthorized)
			moderationRequest(t, off, ep.method, ep.path, testAdminToken, ep.body, ep.disabled)
		})
	}
}

func TestModerationConnections(t *testing.T) {
	start := time.Now()
	clk := &fakeClock{t: start}
	token := moderationToken(t)
	a, _, logs, _ := startAdmin(t, func(c *adminConfig) {
		c.WriteTokenFile = writeToken(t, token)
		c.BanFile = moderationFile(t, "")
	}, func(a *adminServer) { a.now = clk.now })
	p := newPassTool(t)
	a.s.pass.Store(p.cfg)
	proxied(a.s)
	addr := startModeratedGame(t, a)
	host := dialRaw(t, addr)
	if _, err := host.conn.Write(v2tcp6(netip.MustParseAddr("::ffff:192.0.2.7"))); err != nil {
		t.Fatal(err)
	}
	hostID, _, _ := helloAck(t, host, "listed-host")
	sub := claims(start)["sub"].(string)
	if rt, _ := host.auth(p.good(start)); rt != msgOK {
		t.Fatalf("valid sign-in: reply %d", rt)
	}
	create := &writer{}
	create.u8(2)
	create.u32(0)
	create.blob(nil)
	create.blob(nil)
	create.blob(nil)
	rt, r := host.call(msgCreateRoom, create.b)
	if rt != msgRoomJoined {
		t.Fatalf("create: reply %d", rt)
	}
	roomID := r.u64()
	if rt, _ := host.call(msgCreateRoom, create.b); rt != msgRoomJoined {
		t.Fatalf("second create: reply %d", rt)
	}
	guest := dialProxy(t, addr, [4]byte{192, 0, 2, 8})
	guestID, _, _ := helloAck(t, guest, "listed-guest")
	pending := dialProxy(t, addr, [4]byte{192, 0, 2, 9})
	if rt, code := pending.call(msgGetCaps, nil); rt != msgError || code.u32() != errNoHello {
		t.Fatal("pending connection did not reach the server before HELLO")
	}
	clk.add(time.Since(start) + 5*time.Second)
	before := logs.String()
	body := moderationRequest(t, a, http.MethodGet, "/admin/v1/connections", token, "", http.StatusOK)
	if logs.String() != before {
		t.Fatal("the connections request produced a log line")
	}
	var list adminConnections
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if list.Schema != 1 || list.Truncated || len(list.Connections) != 2 || strings.Count(body, `"subject":`) != 1 {
		t.Fatalf("connections = %s", body)
	}
	for i, want := range []adminConnection{
		{UserID: hostID, OnlineID: "listed-host", Subject: sub, Address: "192.0.2.7", Title: "NPWR00001_00", RoomID: roomID},
		{UserID: guestID, OnlineID: "listed-guest", Address: "192.0.2.8", Title: "NPWR00001_00"},
	} {
		got := list.Connections[i]
		if got.ConnectedSeconds < 5 || got.ConnectedSeconds > int64(clk.now().Sub(start)/time.Second) {
			t.Errorf("connection %d age: %d", got.UserID, got.ConnectedSeconds)
		}
		got.ConnectedSeconds = 0
		if got != want {
			t.Errorf("connection %d = %+v, want %+v", i, got, want)
		}
	}
}

// Under -require-pass connect a connection that said HELLO is not signed in until AUTH is accepted, so it is not listed.
func TestModerationConnectionsWaitForSignIn(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	p := newPassTool(t)
	a.s.pass.Store(p.cfg)
	a.s.requireConnectPass = true
	addr := startModeratedGame(t, a)
	early := dialRaw(t, addr)
	id, _, _ := helloAck(t, early, "waiting")
	list := func() adminConnections {
		t.Helper()
		var l adminConnections
		body := moderationRequest(t, a, http.MethodGet, "/admin/v1/connections", token, "", http.StatusOK)
		if err := json.Unmarshal([]byte(body), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	if l := list(); len(l.Connections) != 0 {
		t.Fatalf("a connection waiting to sign in is listed: %+v", l.Connections)
	}
	if rt, _ := early.auth(p.pass(connectClaims(time.Now(), "github:4242"))); rt != msgOK {
		t.Fatalf("AUTH: reply %d", rt)
	}
	if l := list(); len(l.Connections) != 1 || l.Connections[0].UserID != id ||
		l.Connections[0].OnlineID != "waiting" || l.Connections[0].Subject != "github:4242" {
		t.Fatalf("after AUTH: %+v", l.Connections)
	}
}

func TestModerationConnectionsTruncate(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	const cap = 1024
	now := time.Now()
	addr := netip.MustParseAddr("2001:db8::7")
	a.s.mu.Lock()
	for id := uint32(cap); id > 0; id-- {
		a.s.clients[id] = &client{id: id, commID: "NPWR00001_00", addr: addr, connectedAt: now}
	}
	a.s.mu.Unlock()
	for _, truncated := range []bool{false, true} {
		if truncated {
			a.s.mu.Lock()
			a.s.clients[cap+1] = &client{id: cap + 1, commID: "NPWR00001_00", addr: addr, connectedAt: now}
			a.s.mu.Unlock()
		}
		body := moderationRequest(t, a, http.MethodGet, "/admin/v1/connections", token, "", http.StatusOK)
		var list adminConnections
		if err := json.Unmarshal([]byte(body), &list); err != nil {
			t.Fatal(err)
		}
		if list.Truncated != truncated || len(list.Connections) != cap {
			t.Fatalf("%d connections returned, truncated %v, want %d and %v", len(list.Connections), list.Truncated, cap, truncated)
		}
		for i, c := range list.Connections {
			if c.UserID != uint32(i+1) || c.Address != addr.String() {
				t.Fatalf("connection %d: %+v", i, c)
			}
		}
	}
}

// A connection with no communication ID yet is left out, so a listed title is never empty.
func TestModerationConnectionsSkipNoTitle(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	now := time.Now()
	addr := netip.MustParseAddr("192.0.2.8")
	a.s.mu.Lock()
	a.s.clients[1] = &client{id: 1, addr: addr, connectedAt: now}
	a.s.clients[2] = &client{id: 2, commID: "NPWR00001_00", addr: addr, connectedAt: now}
	a.s.mu.Unlock()
	body := moderationRequest(t, a, http.MethodGet, "/admin/v1/connections", token, "", http.StatusOK)
	var list adminConnections
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Connections) != 1 || list.Connections[0].UserID != 2 || list.Connections[0].Title != "NPWR00001_00" {
		t.Fatalf("connections = %s", body)
	}
}

func readModerationBans(t *testing.T, a *adminServer, token string) []adminBanEntry {
	t.Helper()
	body := moderationRequest(t, a, http.MethodGet, "/admin/v1/bans", token, "", http.StatusOK)
	var list struct {
		Schema int
		Bans   []adminBanEntry
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if list.Schema != 1 || list.Bans == nil {
		t.Fatalf("ban list = %s", body)
	}
	return list.Bans
}

func TestModerationBansListAndExpiry(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	a, token := startModeration(t, moderationFile(t, ""), func(a *adminServer) { a.now = clk.now })
	sub := claims(clk.now())["sub"].(string)
	for _, body := range []string{
		fmt.Sprintf(`{"subject":%q,"expires_in_seconds":120}`, sub),
		`{"address":"2001:db8:1:2::a","expires_in_seconds":90}`,
		`{"address":"::ffff:192.0.2.7","expires_in_seconds":60}`,
	} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, body, http.StatusNoContent)
	}
	want := []adminBanEntry{{"address", "192.0.2.7", 60}, {"address", "2001:db8:1:2::/64", 90}, {"subject", sub, 120}}
	if got := readModerationBans(t, a, token); !slices.Equal(got, want) {
		t.Fatalf("bans = %+v, want %+v", got, want)
	}
	clk.add(time.Minute)
	want = []adminBanEntry{{"address", "2001:db8:1:2::/64", 30}, {"subject", sub, 60}}
	if got := readModerationBans(t, a, token); !slices.Equal(got, want) {
		t.Fatalf("bans at first expiry = %+v, want %+v", got, want)
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/unban", token, `{"address":"192.0.2.7"}`, http.StatusNotFound)
	clk.add(time.Minute)
	if got := readModerationBans(t, a, token); len(got) != 0 {
		t.Fatalf("expired bans listed: %+v", got)
	}
}

func TestModerationUnban(t *testing.T) {
	token := moderationToken(t)
	a, _, logs, _ := startAdmin(t, func(c *adminConfig) {
		c.WriteTokenFile = writeToken(t, token)
		c.BanFile = moderationFile(t, "")
	})
	sub := claims(time.Now())["sub"].(string)
	for _, pair := range [][2]string{
		{`{"address":"192.0.2.7"}`, `{"address":"::ffff:192.0.2.7"}`},
		{`{"address":"2001:db8:1:2::a"}`, `{"address":"2001:db8:1:2::b"}`},
		{fmt.Sprintf(`{"subject":%q}`, sub), fmt.Sprintf(`{"subject":%q}`, sub)},
	} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, pair[0], http.StatusNoContent)
		before := logs.String()
		if got := readModerationBans(t, a, token); len(got) != 1 {
			t.Fatalf("after ban: %+v", got)
		}
		if logs.String() != before {
			t.Fatal("the bans request produced a log line")
		}
		moderationRequest(t, a, http.MethodPost, "/admin/v1/unban", token, pair[1], http.StatusNoContent)
		moderationRequest(t, a, http.MethodPost, "/admin/v1/unban", token, pair[1], http.StatusNotFound)
		if got := readModerationBans(t, a, token); len(got) != 0 {
			t.Fatalf("after unban: %+v", got)
		}
		if err := a.reload(); err != nil {
			t.Fatal(err)
		}
		if got := readModerationBans(t, a, token); len(got) != 0 {
			t.Fatalf("removed ban returned after reload: %+v", got)
		}
	}
	pattern := regexp.MustCompile(`msg="moderation action" kind=unban_(address|subject) id=[[:xdigit:]]{8}$`)
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("expected only three ban and three unban log lines, got %d", len(lines))
	}
	for _, i := range []int{1, 3, 5} {
		if !pattern.MatchString(lines[i]) || strings.Contains(lines[i], "192.0.2.7") ||
			strings.Contains(lines[i], "2001:db8:") || strings.Contains(lines[i], sub) {
			t.Fatal("unban logs must carry only the action kind and its opaque ID")
		}
	}
	for _, body := range []string{
		`{}`, `{"address":`, `{"address":"2001:db8:1:2::/64"}`, `{"address":"192.0.2.7:42"}`,
		`{"address":"2001:db8::7%eth0"}`, `{"subject":"invalid"}`,
		fmt.Sprintf(`{"address":"192.0.2.7","subject":%q}`, sub),
		`{"address":"192.0.2.7","expires_in_seconds":60}`,
	} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/unban", token, body, http.StatusBadRequest)
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/unban", token,
		`{"address":"192.0.2.7"}`+strings.Repeat(" ", adminBodyCap), http.StatusRequestEntityTooLarge)
}

func TestAdminStateCountsOnly(t *testing.T) {
	token := moderationToken(t)
	a, _, logs, _ := startAdmin(t, func(c *adminConfig) {
		c.WriteTokenFile = writeToken(t, token)
		c.BanFile = moderationFile(t, "")
	})
	address := "2001:db8::1"
	sub := claims(time.Now())["sub"].(string)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token,
		fmt.Sprintf(`{"address":%q}`, address), http.StatusNoContent)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token,
		fmt.Sprintf(`{"subject":%q}`, sub), http.StatusNoContent)
	body := moderationRequest(t, a, http.MethodGet, "/admin/v1/state", testAdminToken, "", http.StatusOK)
	for _, private := range []string{address, sub, token, testAdminToken} {
		if strings.Contains(body, private) {
			t.Fatal("state included a private value")
		}
	}
	state := readModerationState(t, a)
	if !state.ActionsEnabled || state.Bans.Count != 2 || state.Bans.NextExpirySeconds != nil || state.Kicks == nil || *state.Kicks != 0 {
		t.Fatal("unexpected moderation fields")
	}
	pattern := regexp.MustCompile(`msg="moderation action" kind=ban_(address|subject) id=[[:xdigit:]]{8}$`)
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 || !pattern.MatchString(lines[0]) || !pattern.MatchString(lines[1]) {
		t.Fatal("moderation logs must carry only the action kind and its opaque ID")
	}
}

func TestModerationBanOtherAddress(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	addr := startModeratedGame(t, a)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"192.0.2.7"}`, http.StatusNoContent)
	player := dial(t, addr, "NPWR00001_00", "player", 0)
	if closedWithin(player.conn, 300*time.Millisecond) {
		t.Fatal("a ban of one address closed a connection from another")
	}
}

func TestModerationExpiredBanDoesNotBlock(t *testing.T) {
	a, _ := startModeration(t, moderationFile(t, ""))
	addr := startModeratedGame(t, a)
	banDirect(t, a, a.ln.Addr().(*net.TCPAddr).AddrPort().Addr(), 1)
	time.Sleep(2100 * time.Millisecond)
	player := dial(t, addr, "NPWR00001_00", "player", 0)
	if closedWithin(player.conn, 300*time.Millisecond) {
		t.Fatal("an expired ban still blocked admission")
	}
}

func TestModerationRefusesUnbannableAddresses(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	for _, address := range []string{
		"0.0.0.0", "::", "127.0.0.1", "127.8.9.10", "::1", "224.0.0.1", "ff02::1", "169.254.1.1", "fe80::1",
		"::ffff:0.0.0.0", "::ffff:127.0.0.1", "::ffff:224.0.0.1", "::ffff:169.254.1.1",
		// the stored /64 prefix form is for the ban file only, never the API
		"::/64", "fe80::/64", "ff02::/64", "2001:db8:1:2::/64",
	} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, fmt.Sprintf(`{"address":%q}`, address), http.StatusBadRequest)
	}
	if got := readModerationState(t, a).Bans.Count; got != 0 {
		t.Fatalf("refused bans changed the count to %d", got)
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"192.0.2.1"}`, http.StatusNoContent)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"::ffff:198.51.100.1"}`, http.StatusNoContent)
}

func TestModerationIPv6BanCoversSlash64(t *testing.T) {
	path := moderationFile(t, "")
	a, token := startModeration(t, path)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"2001:db8:1:2::a"}`, http.StatusNoContent)
	now := time.Now().Unix()
	a.s.mu.Lock()
	sameNet := a.moderation.banned(addressBan(netip.MustParseAddr("2001:db8:1:2::b")), now)
	otherNet := a.moderation.banned(addressBan(netip.MustParseAddr("2001:db8:1:3::a")), now)
	a.s.mu.Unlock()
	if !sameNet || otherNet {
		t.Fatalf("ban of one address: same /64 %v, other /64 %v", sameNet, otherNet)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "address 2001:db8:1:2::/64 ") {
		t.Fatalf("stored form %q, %v", data, err)
	}
	if _, err := loadModerationBans(path, time.Now()); err != nil {
		t.Fatalf("stored ban does not load: %v", err)
	}
	for _, bad := range []string{"2001:db8:1:2::a/64", "2001:db8:1:2::/48", "2001:db8:1:2::a"} {
		rec := fmt.Sprintf("address %s %d\n", bad, time.Now().Unix()+60)
		if _, err := loadModerationBans(moderationFile(t, rec), time.Now()); err == nil {
			t.Fatalf("record %q accepted", bad)
		}
	}
	// IPv4 stays exact.
	moderationRequest(t, a, http.MethodPost, "/admin/v1/ban", token, `{"address":"192.0.2.7"}`, http.StatusNoContent)
	a.s.mu.Lock()
	neighbour := a.moderation.banned(addressBan(netip.MustParseAddr("192.0.2.8")), now)
	a.s.mu.Unlock()
	if neighbour {
		t.Fatal("an IPv4 ban covered a neighbouring address")
	}
}

// A connection opened before a ban is not listed under -require-pass connect until AUTH, so the ban cannot close it;
// AUTH must refuse it.
func TestModerationBanRefusesPreAuthConnection(t *testing.T) {
	a, _ := startModeration(t, moderationFile(t, ""))
	p := newPassTool(t)
	a.s.pass.Store(p.cfg)
	a.s.requireConnectPass = true
	addr := startModeratedGame(t, a)
	early := dialRaw(t, addr)
	helloAck(t, early, "early")
	banDirect(t, a, connAddr(early.conn), defaultBanSeconds)
	pass := p.pass(connectClaims(time.Now(), "pre-auth-player"))
	if rt, code := early.auth(pass); rt != msgError || code != errPass {
		t.Fatalf("AUTH after the ban: reply %d, code %d", rt, code)
	}
}
