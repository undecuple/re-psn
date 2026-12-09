package webui

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	docServer = netip.MustParseAddrPort("203.0.113.10:36100")
	docHome   = netip.MustParseAddr("192.168.1.20")
	docPublic = netip.MustParseAddr("198.51.100.7")
)

// docFacts is a run where everything answered: a name that resolved, HELLO, and a probe reply. Each case changes it.
func docFacts(change func(*doctorFacts)) doctorFacts {
	f := doctorFacts{
		Server: "play.example.org:36100", Host: "play.example.org", Port: 36100,
		Resolved: []netip.Addr{docServer.Addr()}, Target: docServer,
		Dial: "ok", Hello: "ok", RTT: 42 * time.Millisecond,
		Seen: docPublic, UDP: "answered", Probes: 1,
		Local: netip.AddrPortFrom(docHome, 50000), UDPSeen: netip.AddrPortFrom(docPublic, 50000),
		Interfaces: []netip.Addr{netip.MustParseAddr("127.0.0.1"), docHome},
	}
	if change != nil {
		change(&f)
	}
	return f
}

func stepResults(d Doctor) map[string]string {
	out := map[string]string{}
	for _, st := range d.Steps {
		out[st.ID] = st.Result
	}
	return out
}

func stepText(d Doctor, id string) string {
	for _, st := range d.Steps {
		if st.ID == id {
			return st.Detail + " | " + strings.Join(st.Advice, " | ")
		}
	}
	return ""
}

func TestAnalyzeDoctor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		facts   doctorFacts
		want    map[string]string
		result  string
		mention map[string][]string // step id -> words its detail or advice must contain
		avoid   map[string][]string // step id -> words it must not contain
	}{
		{
			name: "no NAT: the server sees this computer's own public address",
			facts: docFacts(func(f *doctorFacts) {
				f.Seen, f.Local, f.UDPSeen = docPublic, netip.AddrPortFrom(docPublic, 50000), netip.AddrPortFrom(docPublic, 50000)
				f.Interfaces = []netip.Addr{docPublic}
				f.Relay = false
			}),
			want:    map[string]string{"name": "pass", "tcp": "pass", "udp": "pass", "address": "pass", "port": "pass", "relay": "pass"},
			result:  "pass",
			mention: map[string][]string{"address": {"No router", "198.51.100.7"}, "tcp": {"42 ms"}},
			avoid:   map[string][]string{"address": {"forward"}, "port": {"symmetric"}},
		},
		{
			name:    "NAT that kept the port, relay on",
			facts:   docFacts(func(f *doctorFacts) { f.Relay = true }),
			want:    map[string]string{"name": "pass", "tcp": "pass", "udp": "pass", "address": "warn", "port": "pass", "relay": "pass"},
			result:  "warn",
			mention: map[string][]string{"address": {"NAT", "192.168.1.20", "198.51.100.7", "forward UDP port 3658", "WAN"}, "port": {"kept", "not proof", "symmetric NAT", "does not guess"}, "relay": {"relay is on"}},
			avoid:   map[string][]string{"address": {"carrier-grade NAT, port forwarding on your own router does not help"}},
		},
		{
			name:    "NAT that changed the port, relay off",
			facts:   docFacts(func(f *doctorFacts) { f.UDPSeen = netip.AddrPortFrom(docPublic, 61000) }),
			want:    map[string]string{"address": "warn", "port": "unknown", "relay": "warn"},
			result:  "warn",
			mention: map[string][]string{"port": {"changed", "50000", "61000", "does not show"}, "relay": {"relay is off", "ask the server operator"}},
		},
		{
			name: "carrier-grade NAT: the server sees a 100.64/10 address",
			facts: docFacts(func(f *doctorFacts) {
				f.Seen, f.UDPSeen = netip.MustParseAddr("100.72.1.2"), netip.AddrPortFrom(netip.MustParseAddr("100.72.1.2"), 50000)
			}),
			want:    map[string]string{"address": "warn", "relay": "warn"},
			result:  "warn",
			mention: map[string][]string{"address": {"100.64.0.0/10", "carrier-grade NAT", "port forwarding on your own router does not help", "relay is on"}},
		},
		{
			name: "carrier-grade NAT: this computer has a 100.64/10 address and the server sees another",
			facts: docFacts(func(f *doctorFacts) {
				f.Local = netip.AddrPortFrom(netip.MustParseAddr("100.100.5.6"), 50000)
				f.Interfaces = []netip.Addr{netip.MustParseAddr("100.100.5.6")}
			}),
			want:    map[string]string{"address": "warn"},
			result:  "warn",
			mention: map[string][]string{"address": {"100.100.5.6", "carrier-grade NAT", "does not help"}},
		},
		{
			name: "overlay network: the server sees this computer's own 100.64/10 address",
			facts: docFacts(func(f *doctorFacts) {
				a := netip.MustParseAddr("100.101.0.3")
				f.Seen, f.Local, f.UDPSeen, f.Interfaces = a, netip.AddrPortFrom(a, 50000), netip.AddrPortFrom(a, 50000), []netip.Addr{a}
				f.Relay = true
			}),
			want:    map[string]string{"address": "pass", "port": "pass", "relay": "pass"},
			result:  "pass",
			mention: map[string][]string{"address": {"VPN overlay", "same network"}},
		},
		{
			name:    "UDP blocked",
			facts:   docFacts(func(f *doctorFacts) { f.UDP, f.UDPSeen, f.Probes = "no_answer", netip.AddrPort{}, 12 }),
			want:    map[string]string{"tcp": "pass", "udp": "fail", "address": "warn", "port": "skipped"},
			result:  "fail",
			mention: map[string][]string{"udp": {"No answer to 12 UDP probes", "firewall", "cannot tell which", "UDP port 36100 is open"}},
		},
		{
			name: "server wants a pass before UDP",
			facts: docFacts(func(f *doctorFacts) {
				f.UDP, f.UDPSeen, f.PassNeeded, f.NoToken = "no_token", netip.AddrPort{}, true, true
			}),
			want:    map[string]string{"udp": "unknown", "port": "skipped", "address": "warn"},
			result:  "warn",
			mention: map[string][]string{"udp": {"Could not tell", "sign-in"}, "tcp": {"sign-in pass"}},
		},
		{
			name: "TCP refused",
			facts: docFacts(func(f *doctorFacts) {
				f.Dial, f.Hello, f.Seen, f.UDP, f.UDPSeen = "refused", "", netip.Addr{}, "", netip.AddrPort{}
			}),
			want:    map[string]string{"name": "pass", "tcp": "fail", "udp": "skipped", "address": "skipped", "port": "skipped", "relay": "skipped"},
			result:  "fail",
			mention: map[string][]string{"tcp": {"nothing accepted", "port number", "not be running"}},
			avoid:   map[string][]string{"tcp": {"firewall"}},
		},
		{
			name: "TCP timeout",
			facts: docFacts(func(f *doctorFacts) {
				f.Dial, f.Hello, f.Seen, f.UDP, f.UDPSeen = "timeout", "", netip.Addr{}, "", netip.AddrPort{}
			}),
			want:    map[string]string{"tcp": "fail", "udp": "skipped"},
			result:  "fail",
			mention: map[string][]string{"tcp": {"firewall", "36100"}},
		},
		{
			name: "a port that is not a game server",
			facts: docFacts(func(f *doctorFacts) {
				f.Hello, f.Seen, f.UDP, f.UDPSeen = "not_game", netip.Addr{}, "", netip.AddrPort{}
			}),
			want:    map[string]string{"tcp": "fail", "udp": "skipped"},
			result:  "fail",
			mention: map[string][]string{"tcp": {"not a re-psn game server"}},
		},
		{
			name:    "DNS failure",
			facts:   doctorFacts{Server: "nowhere.example.org:36100", Host: "nowhere.example.org", Port: 36100, LookupErr: "not_found"},
			want:    map[string]string{"name": "fail", "tcp": "skipped", "udp": "skipped", "address": "skipped", "port": "skipped", "relay": "skipped"},
			result:  "fail",
			mention: map[string][]string{"name": {"not found", "spelling"}},
		},
		{
			name:    "DNS timeout",
			facts:   doctorFacts{Server: "slow.example.org:36100", Host: "slow.example.org", Port: 36100, LookupErr: "timeout"},
			want:    map[string]string{"name": "fail"},
			result:  "fail",
			mention: map[string][]string{"name": {"in time", "online"}},
		},
		{
			name:    "a name with only IPv6 addresses",
			facts:   doctorFacts{Server: "v6.example.org:36100", Host: "v6.example.org", Port: 36100, Resolved: []netip.Addr{netip.MustParseAddr("2001:db8::1")}},
			want:    map[string]string{"name": "fail", "tcp": "skipped"},
			result:  "fail",
			mention: map[string][]string{"name": {"IPv4"}},
		},
		{
			name:   "not host:port",
			facts:  doctorFacts{Server: "play.example.org", BadAddress: true},
			want:   map[string]string{"name": "fail", "tcp": "skipped"},
			result: "fail",
		},
		{
			name: "the server sees no address (IPv6 or an old server): could not tell",
			facts: docFacts(func(f *doctorFacts) {
				f.Seen, f.UDP, f.UDPSeen = netip.Addr{}, "no_answer", netip.AddrPort{}
			}),
			want:    map[string]string{"address": "unknown", "relay": "warn"},
			result:  "fail",
			mention: map[string][]string{"address": {"Could not tell"}},
		},
		{
			name: "a server on the same local network",
			facts: docFacts(func(f *doctorFacts) {
				f.Seen, f.UDPSeen = docHome, netip.AddrPortFrom(docHome, 50000)
			}),
			want:    map[string]string{"address": "pass", "port": "pass"},
			result:  "pass",
			mention: map[string][]string{"address": {"local network", "192.168.1.20"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := analyzeDoctor(tc.facts, fullAddr)
			got := stepResults(d)
			if len(d.Steps) != 6 {
				t.Fatalf("want 6 steps, got %d", len(d.Steps))
			}
			for id, want := range tc.want {
				if got[id] != want {
					t.Errorf("step %s: %s, want %s (%s)", id, got[id], want, stepText(d, id))
				}
			}
			if d.Result != tc.result {
				t.Errorf("result %s, want %s", d.Result, tc.result)
			}
			for id, words := range tc.mention {
				for _, w := range words {
					if !strings.Contains(stepText(d, id), w) {
						t.Errorf("step %s does not say %q: %s", id, w, stepText(d, id))
					}
				}
			}
			for id, words := range tc.avoid {
				for _, w := range words {
					if strings.Contains(stepText(d, id), w) {
						t.Errorf("step %s says %q: %s", id, w, stepText(d, id))
					}
				}
			}
			for _, st := range d.Steps {
				if st.Advice == nil || st.Detail == "" || st.Title == "" {
					t.Errorf("step %s is incomplete: %+v", st.ID, st)
				}
				if (st.Result == "fail" || st.Result == "warn") && len(st.Advice) == 0 && st.ID != "address" {
					t.Errorf("step %s is %s but gives no advice", st.ID, st.Result)
				}
			}
		})
	}
}

// A host checking a server it runs at home: the server is this computer's own public address, so the report withholds
// the name and shortens the address everywhere, while the page keeps them in full.
func TestDoctorReportWithholdsOwnPublicServer(t *testing.T) {
	own := netip.MustParseAddr("198.51.100.7") // docPublic: the address the server sees this computer come from
	for _, c := range []struct {
		name   string
		change func(*doctorFacts)
		server string
	}{
		{"dynamic DNS name", func(f *doctorFacts) {
			f.Server, f.Host, f.Resolved, f.Target = "myhome.example.net:36100", "myhome.example.net", []netip.Addr{own}, netip.AddrPortFrom(own, 36100)
		}, "Game server: (name withheld):36100 (withheld: it is this computer's own public address)"},
		{"own address typed in", func(f *doctorFacts) {
			f.Server, f.Host, f.Literal, f.Resolved, f.Target = "198.51.100.7:36100", "198.51.100.7", true, []netip.Addr{own}, netip.AddrPortFrom(own, 36100)
		}, "Game server: 198.51.x.x:36100 (withheld: it is this computer's own public address)"},
		{"on an interface, server saw the LAN address", func(f *doctorFacts) {
			f.Server, f.Host, f.Literal, f.Resolved, f.Target = "198.51.100.7:36100", "198.51.100.7", true, []netip.Addr{own}, netip.AddrPortFrom(own, 36100)
			f.Seen, f.UDPSeen = docHome, netip.AddrPortFrom(docHome, 50000)
			f.Interfaces = append(f.Interfaces, own)
		}, "Game server: 198.51.x.x:36100"},
	} {
		d := buildDoctor(docFacts(c.change), "0.13.0", time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC))
		if !strings.Contains(d.Report, c.server) {
			t.Errorf("%s: report lacks %q:\n%s", c.name, c.server, d.Report)
		}
		for _, leak := range []string{"198.51.100.7", "myhome.example.net"} {
			if strings.Contains(d.Report, leak) {
				t.Errorf("%s: report holds %q:\n%s", c.name, leak, d.Report)
			}
		}
		if !strings.Contains(stepText(d, "tcp"), "198.51.100.7") {
			t.Errorf("%s: the page should keep the full address: %s", c.name, stepText(d, "tcp"))
		}
	}
	// Another computer's public server is not withheld, and a longer address that only contains this one is untouched.
	d := buildDoctor(docFacts(nil), "0.13.0", time.Now())
	if !strings.Contains(d.Report, "Game server: play.example.org:36100\n") || !strings.Contains(d.Report, "203.0.113.10") {
		t.Errorf("a server elsewhere is kept in full:\n%s", d.Report)
	}
	f := docFacts(nil)
	f.Target = netip.AddrPortFrom(netip.MustParseAddr("1.2.3.4"), 36100)
	if got := withholdServer("at 1.2.3.4. not 11.2.3.45 or 1.2.3.40", f); got != "at 1.2.x.x. not 11.2.3.45 or 1.2.3.40" {
		t.Errorf("whole-address match: %q", got)
	}
}

// With no answer, the UDP line names every cause the protocol documents, including a game with direct connections
// turned off and UDP from another address than the game connection.
func TestDoctorUDPAdviceNamesEveryCause(t *testing.T) {
	d := buildDoctor(docFacts(func(f *doctorFacts) { f.UDP, f.UDPSeen, f.Probes = "no_answer", netip.AddrPort{}, 4 }), "", time.Now())
	text := stepText(d, "udp")
	for _, want := range []string{"firewall", "block UDP", "UDP port 36100 is open", "-no-peer-titles", "peer off", "address the game connection came from", "VPN"} {
		if !strings.Contains(text, want) {
			t.Errorf("UDP advice lacks %q: %s", want, text)
		}
	}
}

func TestDoctorReportShortensPublicAddresses(t *testing.T) {
	d := buildDoctor(docFacts(nil), "0.12.0", time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC))
	if !strings.Contains(stepText(d, "address"), "198.51.100.7") {
		t.Fatalf("the page shows the full address: %s", stepText(d, "address"))
	}
	r := d.Report
	for _, want := range []string{"re-psn connection doctor report", "App version: 0.12.0", "Checked: 2026-12-07 10:30 UTC", "Game server: play.example.org:36100", "[OK] Server address", "[CHECK] Address the server sees", "198.51.x.x", "192.168.1.20", "203.0.113.10", "cut to its first two numbers", "keeps in full", "Check it before you post it publicly"} {
		if !strings.Contains(r, want) {
			t.Errorf("report lacks %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "198.51.100.7") {
		t.Errorf("report holds this computer's full public address:\n%s", r)
	}
	if d.CheckedAt != time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("checked_at %d", d.CheckedAt)
	}
}

// fakeGameServer answers HELLO on TCP and, when udp is true, PROBE on UDP at the same port on 127.0.0.1. It hands out
// the token 0x1234 and says the relay is on.
func fakeGameServer(t *testing.T, udp bool) string {
	mode := ""
	if udp {
		mode = "same"
	}
	return startFakeGameServer(t, mode).addr
}

// fakeServer is a fake game server and the title communication IDs its HELLOs named.
type fakeServer struct {
	addr  string
	mu    sync.Mutex
	comms []string
}

func (f *fakeServer) titles() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.comms...)
}

// listenTCPAndUDP listens on TCP at 127.0.0.1 and, when udp is true, on UDP at the same port number. Windows can refuse
// the second bind when the port falls in an excluded port range of the other protocol (Hyper-V, WinNAT), so it tries
// fresh ports, alternating which protocol picks the port, and fails with the last error only after 64 tries.
func listenTCPAndUDP(t *testing.T, udp bool) (net.Listener, *net.UDPConn) {
	t.Helper()
	loopback := net.IPv4(127, 0, 0, 1)
	if !udp {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return ln, nil
	}
	var last error
	for attempt := 0; attempt < 64; attempt++ {
		if attempt%2 == 0 {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: loopback, Port: ln.Addr().(*net.TCPAddr).Port})
			if err != nil {
				ln.Close()
				last = err
				continue
			}
			return ln, pc
		}
		pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: loopback})
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp4", pc.LocalAddr().String())
		if err != nil {
			pc.Close()
			last = err
			continue
		}
		return ln, pc
	}
	t.Fatalf("could not listen on one port for both TCP and UDP in 64 tries; last error: %v", last)
	return nil, nil
}

// startFakeGameServer is fakeGameServer with the UDP answer chosen: "" for none, "same" from the probed port, "other"
// from another UDP port on the same address (as another program on the server's computer could).
func startFakeGameServer(t *testing.T, udp string) *fakeServer {
	t.Helper()
	fs := &fakeServer{}
	ln, pc := listenTCPAndUDP(t, udp != "")
	t.Cleanup(func() { ln.Close() })
	if pc != nil {
		t.Cleanup(func() { pc.Close() })
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				hdr := make([]byte, 3)
				if _, err := io.ReadFull(c, hdr); err != nil {
					return
				}
				body := make([]byte, binary.BigEndian.Uint16(hdr[1:]))
				if _, err := io.ReadFull(c, body); err != nil || hdr[0] != 0x01 || len(body) < 16 {
					return
				}
				fs.mu.Lock()
				fs.comms = append(fs.comms, strings.TrimRight(string(body[4:16]), "\x00"))
				fs.mu.Unlock()
				ack := append([]byte{}, body[:4]...)             // req
				ack = binary.BigEndian.AppendUint32(ack, 7)      // user_id
				ack = append(ack, 127, 0, 0, 1)                  // public_ip
				ack = binary.BigEndian.AppendUint32(ack, 0x1234) // token
				ack = append(ack, 0x01)                          // flags: relay
				c.Write(append([]byte{0x81, 0, byte(len(ack))}, ack...))
				io.Copy(io.Discard, c)
			}(c)
		}
	}()
	if udp != "" {
		out := pc
		if udp == "other" {
			var err error
			if out, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { out.Close() })
		}
		go func() {
			buf := make([]byte, 64)
			for {
				n, from, err := pc.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if n < 17 || string(buf[:4]) != "PSNR" || buf[4] != 0x01 || binary.BigEndian.Uint32(buf[5:]) != 7 || binary.BigEndian.Uint32(buf[9:]) != 0x1234 {
					continue
				}
				reply := append([]byte("PSNR\x81"), from.IP.To4()...)
				reply = binary.BigEndian.AppendUint16(reply, uint16(from.Port))
				out.WriteToUDP(reply, from)
			}
		}()
	}
	fs.addr = ln.Addr().String()
	return fs
}

func loopbackOnly() ([]net.IP, error) { return []net.IP{net.IPv4(127, 0, 0, 1)}, nil }

func TestGatherDoctorAgainstALocalServer(t *testing.T) {
	addr := fakeGameServer(t, true)
	f := gatherDoctor(context.Background(), addr, "", loopbackOnly)
	if !f.Literal || f.Dial != "ok" || f.Hello != "ok" || f.UDP != "answered" || !f.Relay {
		t.Fatalf("facts: %+v", f)
	}
	if f.Seen != netip.MustParseAddr("127.0.0.1") || f.UDPSeen.Port() != f.Local.Port() || f.Local.Port() == 0 {
		t.Fatalf("addresses: seen %v udp %v local %v", f.Seen, f.UDPSeen, f.Local)
	}
	d := buildDoctor(f, "synthetic", time.Now())
	if got := stepResults(d); got["udp"] != "pass" || got["address"] != "pass" || got["port"] != "pass" {
		t.Fatalf("steps: %v", got)
	}
}

func TestGatherDoctorUDPUnanswered(t *testing.T) {
	old := doctorProbeWait
	doctorProbeWait = 600 * time.Millisecond
	t.Cleanup(func() { doctorProbeWait = old })
	addr := fakeGameServer(t, false)
	f := gatherDoctor(context.Background(), addr, "", loopbackOnly)
	if f.Hello != "ok" || f.UDP != "no_answer" || f.Probes < 2 {
		t.Fatalf("facts: %+v", f)
	}
}

// A reply from the server's address but another UDP port is not the game server's answer: the probe stays unanswered,
// and the advice still names a UDP port other than the TCP one.
func TestGatherDoctorIgnoresAReplyFromAnotherPort(t *testing.T) {
	old := doctorProbeWait
	doctorProbeWait = 600 * time.Millisecond
	t.Cleanup(func() { doctorProbeWait = old })
	fs := startFakeGameServer(t, "other")
	f := gatherDoctor(context.Background(), fs.addr, "", loopbackOnly)
	if f.Hello != "ok" || f.UDP != "no_answer" || f.UDPSeen.IsValid() || f.Probes < 2 {
		t.Fatalf("a reply from another port was taken: %+v", f)
	}
	d := buildDoctor(f, "synthetic", time.Now())
	if got := stepResults(d); got["udp"] != "fail" {
		t.Fatalf("steps: %v", got)
	}
	if !strings.Contains(stepText(d, "udp"), "another UDP port than its TCP port") {
		t.Fatalf("udp advice: %s", stepText(d, "udp"))
	}
}

// HELLO names the game's title ID when one is given, and the made-up check title only when none is.
func TestGatherDoctorSaysHelloWithTheTitle(t *testing.T) {
	fs := startFakeGameServer(t, "same")
	f := gatherDoctor(context.Background(), fs.addr, "NPWR00860_00", loopbackOnly)
	if f.Hello != "ok" || f.Title != "NPWR00860_00" {
		t.Fatalf("facts: %+v", f)
	}
	f = gatherDoctor(context.Background(), fs.addr, "", loopbackOnly)
	if f.Hello != "ok" || f.Title != "" {
		t.Fatalf("facts: %+v", f)
	}
	if got := fs.titles(); len(got) != 2 || got[0] != "NPWR00860_00" || got[1] != doctorTitle {
		t.Fatalf("HELLO titles: %q", got)
	}
}

// The UDP and relay lines say which rules they reflect: the game's title ID, or the server's default rules.
func TestDoctorSaysWhichRules(t *testing.T) {
	d := buildDoctor(docFacts(nil), "synthetic", time.Now())
	for _, id := range []string{"udp", "relay"} {
		if txt := stepText(d, id); !strings.Contains(txt, "server's default rules") || !strings.Contains(txt, "may have its own rules") {
			t.Errorf("%s does not say it reflects the default rules: %s", id, txt)
		}
	}
	if !strings.Contains(d.Report, "Title ID: none (the server's default rules)") || d.Title != "" {
		t.Errorf("report: %s", d.Report)
	}
	d = buildDoctor(docFacts(func(f *doctorFacts) { f.Title = "NPWR00860_00" }), "synthetic", time.Now())
	for _, id := range []string{"udp", "relay"} {
		if txt := stepText(d, id); !strings.Contains(txt, "for the title ID NPWR00860_00") || strings.Contains(txt, "default rules") {
			t.Errorf("%s: %s", id, txt)
		}
	}
	if !strings.Contains(d.Report, "Title ID: NPWR00860_00") || d.Title != "NPWR00860_00" {
		t.Errorf("report: %s", d.Report)
	}
	d = buildDoctor(docFacts(func(f *doctorFacts) { f.Dial = "refused" }), "synthetic", time.Now())
	for _, id := range []string{"udp", "relay"} {
		if txt := stepText(d, id); strings.Contains(txt, "rules") {
			t.Errorf("a step not tried names rules: %s", txt)
		}
	}
}

func TestGatherDoctorRefusedAndBadAddress(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	f := gatherDoctor(context.Background(), addr, "", loopbackOnly)
	if f.Dial != "refused" || f.Hello != "" {
		t.Fatalf("facts: %+v", f)
	}
	for _, bad := range []string{"play.example.org", ":36100", "play.example.org:0", "play.example.org:x"} {
		if f := gatherDoctor(context.Background(), bad, "", loopbackOnly); !f.BadAddress {
			t.Errorf("%q: %+v", bad, f)
		}
	}
	if f := gatherDoctor(context.Background(), "[2001:db8::1]:36100", "", loopbackOnly); f.Target.IsValid() || f.Dial != "" {
		t.Errorf("an IPv6 literal must not be dialled: %+v", f)
	}
}

func TestDoctorRoute(t *testing.T) {
	f := serveUI(t)
	var asked, titles []string
	f.server.doctor = func(_ context.Context, server, title string, _ addrLister) doctorFacts {
		asked, titles = append(asked, server), append(titles, title)
		return docFacts(func(x *doctorFacts) { x.Server, x.Title = server, title })
	}
	callUI(t, f, f.token, "/api/doctor", struct{}{}, 403) // no workspace chosen yet
	saveRole(t, f, "host", nil)
	callUI(t, f, f.token, "/api/doctor", struct{}{}, 403)
	saveRole(t, f, "play", nil)
	b := callUI(t, f, f.token, "/api/doctor", struct{}{}, 400)
	if !strings.Contains(string(b), "game server address first") {
		t.Fatalf("no server: %s", b)
	}
	saveRole(t, f, "play", map[string]any{"server": "play.example.org:36100"})
	callUI(t, f, f.token, "/api/doctor", map[string]any{"server": "other.example.org:1"}, 400)
	callUI(t, f, "", "/api/doctor", struct{}{}, 401)
	b = callUI(t, f, f.token, "/api/doctor", struct{}{}, 200)
	var d Doctor
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "play.example.org:36100" || d.Server != "play.example.org:36100" || len(d.Steps) != 6 || d.Report == "" {
		t.Fatalf("asked %v, answer %s", asked, b)
	}
	if strings.Contains(string(b), f.token) {
		t.Fatal("the answer holds the UI token")
	}

	// The title: the Play page's, else the saved games' for this server when they agree on one, else none.
	for _, bad := range []string{"NPWR 0001", "NPWR00860_000", "<b>", "NPWR\u202e1"} {
		callUI(t, f, f.token, "/api/doctor", map[string]any{"title": bad}, 400)
	}
	callUI(t, f, f.token, "/api/doctor", map[string]any{"title": "NPWR00860_00"}, 200)
	addServer(t, f, "Here", "play.example.org:36100", "", 200)
	addServer(t, f, "Elsewhere", "other.example.org:36100", "", 200)
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": "Elsewhere", "server": "other.example.org:36100", "title_id": "NPWR00002_00"}, 200)
	callUI(t, f, f.token, "/api/doctor", struct{}{}, 200)
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": "Here", "server": "play.example.org:36100", "title_id": "NPWR00001_00"}, 200)
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": "Here too", "server": "play.example.org:36100"}, 200)
	b = callUI(t, f, f.token, "/api/doctor", struct{}{}, 200)
	if err := json.Unmarshal(b, &d); err != nil || d.Title != "NPWR00001_00" {
		t.Fatalf("answer %s %v", b, err)
	}
	callUI(t, f, f.token, "/api/doctor", map[string]any{"title": "NPWR00860_00"}, 200)
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": "Other game", "server": "play.example.org:36100", "title_id": "NPWR00003_00"}, 200)
	callUI(t, f, f.token, "/api/doctor", map[string]any{"title": ""}, 200)
	want := []string{"", "NPWR00860_00", "", "NPWR00001_00", "NPWR00860_00", ""}
	if strings.Join(titles, ",") != strings.Join(want, ",") {
		t.Fatalf("titles %q, want %q", titles, want)
	}
}
