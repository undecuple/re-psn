package main

import (
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// setRules parses body and makes it the server's rules, as a start with -title-rules would.
func setRules(t *testing.T, s *Server, body string) {
	t.Helper()
	r, err := parseTitleRules([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
}

// relayRefused checks that a datagram from a to b is dropped as relay_disabled and a stream from a to b gets ERROR
// no relay (9).
func relayRefused(t *testing.T, s *Server, addr string, a, b player, ub *net.UDPConn) {
	t.Helper()
	srv, _ := net.ResolveUDPAddr("udp", addr)
	before := s.udpDrops.relayDisabled.Load()
	udpSock(t).WriteTo(relayPkt(a, a.token, b.id, "hi"), srv)
	if ub != nil {
		if got := recvWithin(ub, 400*time.Millisecond); got != nil {
			t.Fatalf("relayed a datagram: %q", got)
		}
	}
	waitUDPCount(t, &s.udpDrops.relayDisabled, before+1)
	w := &writer{}
	w.u32(a.id)
	w.u32(a.token)
	w.u32(b.id)
	w.u16(3658)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := &writer{}
	req.u32(1)
	req.bytes(w.b)
	writePacket(conn, msgStreamConnect, req.b)
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	rt, body, err := readPacket(conn)
	if err != nil {
		t.Fatalf("stream: no reply: %v", err)
	}
	r := &reader{b: body}
	r.u32()
	if code := r.u32(); rt != msgError || r.err != nil || code != errNoRelay {
		t.Fatalf("stream: reply 0x%02X code %d, want ERROR %d (no relay)", rt, code, errNoRelay)
	}
}

// Defaults apply to a title with no entry; a title's own entry replaces the defaults; no file means nothing is off.
func TestTitleRulesDefaultsAndOverride(t *testing.T) {
	s := NewServer(10, false)
	for _, id := range []string{offTitle, onTitle, "OTHER"} {
		if s.peerOff(id) || s.relayOff(id) {
			t.Fatalf("%s off without rules", id)
		}
	}
	setRules(t, s, `{"version":1,"defaults":{"peer":false},"titles":{"`+offTitle+`":{"relay":false},"`+onTitle+`":{"max_rooms":5}}}`)
	if !s.peerOff("OTHER") || !s.relayOff("OTHER") {
		t.Fatal("defaults peer false not applied to an unlisted title")
	}
	if s.peerOff(offTitle) || !s.relayOff(offTitle) {
		t.Fatalf("title entry with relay false: peerOff %v relayOff %v, want false true", s.peerOff(offTitle), s.relayOff(offTitle))
	}
	if s.peerOff(onTitle) || s.relayOff(onTitle) {
		t.Fatal("a title entry without switches took the defaults' peer false")
	}
	// Without defaults, an unlisted title keeps the server's behaviour.
	setRules(t, s, `{"version":1,"titles":{"`+offTitle+`":{"peer":false}}}`)
	if s.peerOff("OTHER") || s.relayOff("OTHER") || !s.peerOff(offTitle) || !s.relayOff(offTitle) {
		t.Fatal("rules without defaults")
	}
}

// peer true or relay true never undo -no-peer-titles or a relay that is off for the whole server.
func TestPeerOffRuleAndFlagStricterWins(t *testing.T) {
	s, addr := startRelay(t, true)
	s.mu.Lock()
	s.noPeer = map[string]bool{offTitle: true}
	s.mu.Unlock()
	setRules(t, s, `{"version":1,"defaults":{"peer":true,"relay":true},"titles":{"`+offTitle+`":{"peer":true,"relay":true}}}`)
	off, flags := joinTitle(t, addr, offTitle, "alice")
	if flags&1 != 0 {
		t.Fatalf("relay flag set for a -no-peer-titles title with peer true: %d", flags)
	}
	if bits, _ := getCaps(t, off); bits != capAlways {
		t.Fatalf("-no-peer-titles title with peer true: bits %#x, want %#x", bits, uint32(capAlways))
	}

	s2, addr2 := startRelay(t, false)
	setRules(t, s2, `{"version":1,"titles":{"`+onTitle+`":{"peer":true,"relay":true}}}`)
	on, flags := joinTitle(t, addr2, onTitle, "bob")
	if flags&1 != 0 {
		t.Fatalf("relay flag set with -relay off: %d", flags)
	}
	if bits, _ := getCaps(t, on); bits != capAlways|capProbe {
		t.Fatalf("relay true with -relay off: bits %#x", bits)
	}
}

// A title with peer false is treated like one in -no-peer-titles: no probe reply, no endpoint, no relay flag,
// no CAPS probe or relay bit, no relayed datagram or stream. Another title is not affected.
func TestPeerOffRuleLikeNoPeerTitles(t *testing.T) {
	s, addr := startRelay(t, true)
	setRules(t, s, `{"version":1,"titles":{"`+offTitle+`":{"peer":false}}}`)
	a, flags := joinTitle(t, addr, offTitle, "alice")
	if flags&1 != 0 {
		t.Fatalf("relay flag set for a peer false title: %d", flags)
	}
	b, _ := joinTitle(t, addr, offTitle, "bob")
	meet(t, a, b)
	if bits, _ := getCaps(t, a); bits != capAlways {
		t.Fatalf("peer false: bits %#x, want %#x", bits, uint32(capAlways))
	}

	srv, _ := net.ResolveUDPAddr("udp", addr)
	ub := udpSock(t)
	pkt := append([]byte(udpMagic), udpProbe)
	pkt = append(pkt, byte(b.id>>24), byte(b.id>>16), byte(b.id>>8), byte(b.id))
	pkt = append(pkt, byte(b.token>>24), byte(b.token>>16), byte(b.token>>8), byte(b.token))
	pkt = append(pkt, 127, 0, 0, 1)
	ub.WriteTo(pkt, srv)
	if got := recvWithin(ub, 400*time.Millisecond); got != nil {
		t.Fatalf("a probe from a peer false title was answered: %q", got)
	}
	s.mu.Lock()
	port := s.clients[b.id].udpPort
	s.mu.Unlock()
	if port != 0 {
		t.Fatalf("recorded UDP port %d for a peer false title", port)
	}
	relayRefused(t, s, addr, a, b, ub)

	on, flags := joinTitle(t, addr, onTitle, "carol")
	if flags&1 == 0 {
		t.Fatalf("relay flag missing for another title: %d", flags)
	}
	if bits, _ := getCaps(t, on); bits != capAlways|capProbe|capRelay {
		t.Fatalf("another title: bits %#x", bits)
	}
	probeFrom(t, udpSock(t), addr, on)
}

// relay false keeps the probe but drops the relay, its flag, its CAPS bit and its routes for that title only.
func TestRelayOffRuleOnlyThatTitle(t *testing.T) {
	s, addr := startRelay(t, true)
	s.relayForce = true
	setRules(t, s, `{"version":1,"titles":{"`+offTitle+`":{"relay":false}}}`)
	a, flags := joinTitle(t, addr, offTitle, "alice")
	if flags&1 != 0 {
		t.Fatalf("relay flag set for a relay false title: %d", flags)
	}
	b, _ := joinTitle(t, addr, offTitle, "bob")
	if bits, _ := getCaps(t, a); bits != capAlways|capProbe {
		t.Fatalf("relay false: bits %#x, want %#x", bits, uint32(capAlways|capProbe))
	}
	ub := udpSock(t)
	probeFrom(t, ub, addr, b) // the probe still works
	meet(t, a, b)
	r := b.c.next(msgRoute)
	r.u64()
	if who, fl := r.u32(), r.u8(); who != a.id || fl != 0 {
		t.Fatalf("relay false: route about %d flags %d, want no relay", who, fl)
	}
	relayRefused(t, s, addr, a, b, ub)

	c, flags := joinTitle(t, addr, onTitle, "carol")
	d, _ := joinTitle(t, addr, onTitle, "dave")
	if flags&1 == 0 {
		t.Fatalf("relay flag missing for another title: %d", flags)
	}
	meet(t, c, d)
	r = d.c.next(msgRoute)
	r.u64()
	if who, fl := r.u32(), r.u8(); who != c.id || fl != routeStreamRelay {
		t.Fatalf("another title: route about %d flags %d", who, fl)
	}
}

// A reload changes the next decision for a player already connected: CAPS and the probe follow the new file.
func TestTitleRulesReloadAppliesToNewDecisions(t *testing.T) {
	s, addr := startRelay(t, true)
	p := writeRules(t, `{"version":1,"titles":{"`+offTitle+`":{"max_rooms":5}}}`)
	r, err := loadTitleRules(p)
	if err != nil {
		t.Fatal(err)
	}
	s.titleRules.Store(&titleRulesState{rules: r})
	a, _ := joinTitle(t, addr, offTitle, "alice")
	if bits, _ := getCaps(t, a); bits != capAlways|capProbe|capRelay {
		t.Fatalf("before reload: bits %#x", bits)
	}
	probeFrom(t, udpSock(t), addr, a)

	reload := func(body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.reloadTitleRules(p); err != nil {
			t.Fatal(err)
		}
	}
	reload(`{"version":1,"titles":{"` + offTitle + `":{"peer":false}}}`)
	if bits, _ := getCaps(t, a); bits != capAlways {
		t.Fatalf("after reload to peer false: bits %#x", bits)
	}
	u := udpSock(t)
	srv, _ := net.ResolveUDPAddr("udp", addr)
	pkt := append([]byte(udpMagic), udpProbe)
	pkt = append(pkt, byte(a.id>>24), byte(a.id>>16), byte(a.id>>8), byte(a.id))
	pkt = append(pkt, byte(a.token>>24), byte(a.token>>16), byte(a.token>>8), byte(a.token))
	pkt = append(pkt, 127, 0, 0, 1)
	u.WriteTo(pkt, srv)
	if got := recvWithin(u, 400*time.Millisecond); got != nil {
		t.Fatalf("probe answered after reload to peer false: %q", got)
	}

	reload(`{"version":1,"titles":{"` + offTitle + `":{"relay":false}}}`)
	if bits, _ := getCaps(t, a); bits != capAlways|capProbe {
		t.Fatalf("after reload to relay false: bits %#x", bits)
	}
	reload(`{"version":1}`)
	if bits, _ := getCaps(t, a); bits != capAlways|capProbe|capRelay {
		t.Fatalf("after reload to no rule: bits %#x", bits)
	}
}

// Without a rules file, or with one that sets no switch, CAPS and HELLO_ACK are what they are without the feature.
func TestTitleRulesNoSwitchChangesNothing(t *testing.T) {
	for _, body := range []string{"", `{"version":1,"defaults":{"max_player_rooms":4},"titles":{"` + offTitle + `":{"max_rooms":1}}}`} {
		for _, relay := range []bool{false, true} {
			s, addr := startRelay(t, relay)
			if body != "" {
				setRules(t, s, body)
			}
			p, flags := joinTitle(t, addr, offTitle, "alice")
			want := uint32(capAlways | capProbe)
			var wantFlag uint8
			if relay {
				want |= capRelay
				wantFlag = 1
			}
			if bits, _ := getCaps(t, p); bits != want || flags&1 != wantFlag {
				t.Fatalf("file %q relay %v: bits %#x flags %d", body, relay, bits, flags)
			}
			probeFrom(t, udpSock(t), addr, p)
		}
	}
}

// One decision reads the rules once: while a reload swaps between a file with relay false and one with peer false for
// the same title, relayOff is always true and CAPS is always one file's bit set, never a mix of the two.
func TestTitleRulesOneSnapshotPerDecision(t *testing.T) {
	s := NewServer(10, false)
	s.relay = true
	parse := func(body string) *titleRulesState {
		r, err := parseTitleRules([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return &titleRulesState{rules: r}
	}
	relayFalse := parse(`{"version":1,"titles":{"` + offTitle + `":{"relay":false}}}`)
	peerFalse := parse(`{"version":1,"titles":{"` + offTitle + `":{"peer":false}}}`)
	s.titleRules.Store(relayFalse)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				s.titleRules.Store(peerFalse)
			} else {
				s.titleRules.Store(relayFalse)
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()
	c := &client{commID: offTitle}
	s.mu.Lock()
	defer s.mu.Unlock()
	deadline := time.Now().Add(200 * time.Millisecond)
	for n := 0; time.Now().Before(deadline); n++ {
		if !s.relayOff(offTitle) || !s.relayOffPair(onTitle, offTitle) {
			t.Fatalf("decision %d: relay allowed for a title both files turn it off for", n)
		}
		if bits := s.capsFor(c); bits != capAlways && bits != capAlways|capProbe {
			t.Fatalf("decision %d: bits %#x match neither file", n, bits)
		}
	}
}
