package webui

// The connection doctor: one explicit check of the saved game server that turns what the protocol already reports into
// a checklist with plain advice. It uses a name lookup, one game connection (HELLO under a throwaway name) and a few
// UDP PROBE datagrams (docs/protocol.md section 9.2). It never signs in, joins a room or contacts anything else.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/undecuple/re-psn/app/internal/client"
)

// doctorTitle is the communication ID the doctor says HELLO with when no game's is known. No real title has it, so the
// server applies its default rules; it is the same one the Play check uses without a title ID.
const doctorTitle = "RE-PSN-CHECK"

// validDoctorTitle reports whether t can be sent as a title communication ID: 1 to 12 letters, digits, - or _, the same
// rule as the Play page's title box.
func validDoctorTitle(t string) bool {
	if t == "" || len(t) > 12 {
		return false
	}
	for _, r := range t {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// The doctor's time limits. The whole run stays well under the page's 30 s request limit and the UI write timeout.
var (
	doctorLookupWait = 4 * time.Second
	doctorDialWait   = 4 * time.Second
	doctorHelloWait  = 4 * time.Second
	doctorProbeWait  = 3 * time.Second
	doctorProbeEvery = 250 * time.Millisecond
)

// gameP2PPort is the UDP port a game takes peer traffic on unless the runtime is told otherwise (docs/connecting.md).
const gameP2PPort = 3658

// doctorFacts is what one run measured. Every field is a fact from the network or this computer; analyzeDoctor turns
// them into words. A zero value means "not measured".
type doctorFacts struct {
	Server     string // the saved game server, as typed
	Title      string // the title communication ID HELLO used; empty means doctorTitle, the server's default rules
	Host       string
	Port       uint16
	BadAddress bool // Server is not host:port

	Literal   bool         // Host is an IP address, so no lookup was needed
	Resolved  []netip.Addr // what the name resolved to, at most 8
	LookupErr string       // "", "not_found", "timeout" or "failed"
	Target    netip.AddrPort

	Dial  string // "", "ok", "refused", "timeout" or "other"
	Hello string // "", "ok", "timeout", "server_error" or "not_game"
	RTT   time.Duration

	Seen       netip.Addr // the address the server saw the game connection come from (HELLO_ACK public_ip)
	Relay      bool       // HELLO_ACK flag: the server relays
	PassNeeded bool       // HELLO_ACK flag: the server wants a sign-in pass
	NoToken    bool       // HELLO_ACK gave no UDP token, so a probe would be refused

	UDP     string         // "", "answered", "no_answer", "no_socket" or "no_token"
	Probes  int            // probes sent
	Local   netip.AddrPort // this computer's address and UDP port towards the server
	UDPSeen netip.AddrPort // the address and port the server saw the probe come from

	Interfaces       []netip.Addr // this computer's interface addresses
	InterfacesFailed bool
}

// DoctorStep is one line of the checklist. Result is "pass", "warn", "fail", "unknown" or "skipped".
type DoctorStep struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Result string   `json:"result"`
	Detail string   `json:"detail"`
	Advice []string `json:"advice"`
}

// Doctor is the answer to one run. Report is the plain-text copy for asking for help: it holds no token, key, pass or
// other player's name, this computer's public address in it is shortened, and so is the server's when it is this
// computer's own (see reportFooter for what stays in full).
type Doctor struct {
	Server    string       `json:"server"`
	Title     string       `json:"title"` // the title communication ID checked, empty for the server's default rules
	CheckedAt int64        `json:"checked_at"`
	Result    string       `json:"result"`
	Summary   string       `json:"summary"`
	Steps     []DoctorStep `json:"steps"`
	Report    string       `json:"report"`
}

// doctorRunner measures one server. It is a field on Server so tests can inject facts.
// title is the game's communication ID, or empty to check under the server's default rules.
type doctorRunner func(ctx context.Context, server, title string, list addrLister) doctorFacts

// runDoctor measures, then describes. It never fails: whatever could not be measured is said in the steps.
func (s *Server) runDoctor(ctx context.Context, server, title string) Doctor {
	f := s.doctor(ctx, server, title, s.addrs)
	return buildDoctor(f, s.opts.Version, time.Now())
}

// buildDoctor makes the page's answer and the report from the same facts. The page shows this computer's addresses
// in full; the report shortens public ones. When the game server is this computer's own public address (a host checking
// a server it runs at home), the report also withholds the server's name and shortens its address.
func buildDoctor(f doctorFacts, version string, now time.Time) Doctor {
	d := analyzeDoctor(f, fullAddr)
	d.CheckedAt = now.UnixMilli()
	short := analyzeDoctor(f, shortAddr)
	var b strings.Builder
	b.WriteString("re-psn connection doctor report\n")
	if version != "" {
		fmt.Fprintf(&b, "App version: %s\n", version)
	}
	fmt.Fprintf(&b, "Checked: %s\n", now.UTC().Format("2006-01-02 15:04 UTC"))
	own := ownPublicServer(f)
	if own {
		fmt.Fprintf(&b, "Game server: %s (withheld: it is this computer's own public address)\n", reportServerName(f))
	} else {
		fmt.Fprintf(&b, "Game server: %s\n", f.Server)
	}
	if f.Title != "" {
		fmt.Fprintf(&b, "Title ID: %s\n", f.Title)
	} else {
		b.WriteString("Title ID: none (the server's default rules)\n")
	}
	fmt.Fprintf(&b, "Summary: %s\n", short.Summary)
	for _, st := range short.Steps {
		fmt.Fprintf(&b, "\n[%s] %s\n  %s\n", reportWord[st.Result], st.Title, st.Detail)
		for _, a := range st.Advice {
			fmt.Fprintf(&b, "  - %s\n", a)
		}
	}
	b.WriteString("\n" + reportFooter + "\n")
	d.Report = b.String()
	if own {
		d.Report = withholdServer(d.Report, f)
	}
	return d
}

// reportFooter says what the report leaves out and what it keeps in full, so a player knows what to check before
// posting it.
const reportFooter = "This report holds no passwords, tokens or keys and no other player's name. This computer's public address is cut to its first two numbers, and so is the game server's when it is this computer's own. It keeps in full: the game server's address and name and the addresses the name points to, and this computer's local network, link-local and 100.64.0.0/10 (VPN or carrier-grade NAT) addresses. Check it before you post it publicly."

// ownPublicServer reports whether the game server is at this computer's own public address: the address is public and
// is one of this computer's interface addresses or the address the server saw this computer come from.
func ownPublicServer(f doctorFacts) bool {
	a := f.Target.Addr()
	if !f.Target.IsValid() || !a.Is4() || addrKind(a) != "other" {
		return false
	}
	return a == f.Seen || f.UDPSeen.IsValid() && a == f.UDPSeen.Addr() || containsAddr(f.Interfaces, a)
}

// reportServerName is the saved game server as the report shows it when it is this computer's own public address: a
// number is shortened, a name is withheld, and the port is kept.
func reportServerName(f doctorFacts) string {
	port := strconv.Itoa(int(f.Port))
	if f.Literal {
		return shortAddr(f.Target.Addr()) + ":" + port
	}
	return "(name withheld):" + port
}

// withholdServer replaces the server's name and its full address everywhere in a report, for a server at this
// computer's own public address. An address is matched whole, so 1.2.3.4 does not touch 11.2.3.45.
func withholdServer(report string, f doctorFacts) string {
	if !f.Literal && f.Host != "" {
		report = strings.ReplaceAll(report, f.Host, "(name withheld)")
	}
	full := f.Target.Addr().String()
	re := regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(full) + `($|[^0-9])`)
	return re.ReplaceAllString(report, "${1}"+shortAddr(f.Target.Addr())+"${2}")
}

var reportWord = map[string]string{"pass": "OK", "warn": "CHECK", "fail": "PROBLEM", "unknown": "COULD NOT TELL", "skipped": "NOT TRIED"}

// fullAddr and shortAddr write one of this computer's addresses. shortAddr keeps private, shared, link-local and
// loopback addresses (they say nothing about where someone is) and cuts a public one to its first two numbers.
func fullAddr(a netip.Addr) string { return a.String() }
func shortAddr(a netip.Addr) string {
	if !a.Is4() || addrKind(a) != "other" {
		return a.String()
	}
	b := a.As4()
	return fmt.Sprintf("%d.%d.x.x", b[0], b[1])
}

// addrKind is addressKind for a netip.Addr.
func addrKind(a netip.Addr) string {
	if !a.IsValid() {
		return "unknown"
	}
	return addressKind(net.IP(a.AsSlice()))
}

var resultRank = map[string]int{"pass": 0, "skipped": 0, "unknown": 1, "warn": 2, "fail": 3}

// analyzeDoctor turns facts into the checklist. It is pure: tests drive it with a table. me writes this computer's own
// addresses (in full on the page, shortened in the report).
func analyzeDoctor(f doctorFacts, me func(netip.Addr) string) Doctor {
	d := Doctor{Server: f.Server, Title: f.Title, Steps: []DoctorStep{}}
	add := func(st DoctorStep) {
		if st.Advice == nil {
			st.Advice = []string{}
		}
		d.Steps = append(d.Steps, st)
	}
	port := strconv.Itoa(int(f.Port))
	// A server may have its own rules per game (UDP and relay among them), so the UDP and relay lines say which rules
	// they reflect.
	rules := " This was checked for the title ID " + f.Title + "."
	if f.Title == "" {
		rules = " This was checked under the server's default rules, without a game's title ID; your game may have its own rules on this server, so its result can differ. Set the title communication ID on the Play page to check for your game."
	}

	// 1. The name.
	name := DoctorStep{ID: "name", Title: "Server address"}
	switch {
	case f.BadAddress:
		name.Result, name.Detail = "fail", "The saved game server is not a host name or address followed by a port, such as play.example.org:36100."
		name.Advice = []string{"Enter the game server as host:port in Game server above and save it."}
	case f.Literal && !f.Target.IsValid():
		name.Result, name.Detail = "fail", "The address is an IPv6 address. Games on re-psn servers connect over IPv4 only."
		name.Advice = []string{"Ask the server operator for the server's IPv4 address or a name that has one."}
	case f.Literal:
		name.Result, name.Detail = "pass", "The address is a number, so no name lookup was needed."
	case f.LookupErr == "not_found":
		name.Result, name.Detail = "fail", "The name "+f.Host+" was not found."
		name.Advice = []string{"Check the spelling of the server address.", "Ask the server operator for the exact address."}
	case f.LookupErr != "":
		name.Result, name.Detail = "fail", "The name "+f.Host+" could not be looked up."
		if f.LookupErr == "timeout" {
			name.Detail = "The name " + f.Host + " could not be looked up in time."
		}
		name.Advice = []string{"Check that this computer is online and can open other sites.", "Try again in a minute; the name service may be slow or down."}
	case !f.Target.IsValid():
		name.Result, name.Detail = "fail", "The name "+f.Host+" has only IPv6 addresses. Games on re-psn servers connect over IPv4 only."
		name.Advice = []string{"Ask the server operator for an IPv4 address or a name that has one."}
	default:
		name.Result, name.Detail = "pass", "The name "+f.Host+" points to "+addrList(f.Resolved)+"."
		if len(f.Resolved) > 1 {
			name.Detail += " The doctor used " + f.Target.Addr().String() + "."
		}
	}
	add(name)
	reached := name.Result == "pass"

	// 2. The game connection over TCP.
	tcp := DoctorStep{ID: "tcp", Title: "Game port (TCP " + port + ")"}
	switch {
	case !reached:
		tcp.Result, tcp.Detail = "skipped", "Not tried: the server address has to work first."
	case f.Dial == "refused":
		tcp.Result, tcp.Detail = "fail", "The computer at "+f.Target.Addr().String()+" answered, but nothing accepted a connection on port "+port+"."
		tcp.Advice = []string{"Check the port number with the server operator (36100 is the usual one).", "The server may not be running; ask its operator."}
	case f.Dial == "timeout":
		tcp.Result, tcp.Detail = "fail", "No answer from "+f.Target.String()+" in time."
		tcp.Advice = []string{"Allow re-psn and your game through this computer's firewall, including outgoing connections.", "A firewall or router on the server's side may block port " + port + "; ask the server operator.", "Check the server address; the computer there may be off or on another network."}
	case f.Dial != "ok":
		tcp.Result, tcp.Detail = "fail", "Could not connect to "+f.Target.String()+": the network said it cannot be reached."
		tcp.Advice = []string{"Check that this computer is online.", "Check the server address with the server operator."}
	case f.Hello == "ok":
		tcp.Result, tcp.Detail = "pass", "Connected to "+f.Target.String()+" and the game server answered"+rttWords(f.RTT)+"."
		if f.PassNeeded {
			tcp.Detail += " The server wants a sign-in pass before a game counts as signed in."
		}
	case f.Hello == "timeout":
		tcp.Result, tcp.Detail = "fail", "Connected to "+f.Target.String()+", but no game server answered in time."
		tcp.Advice = []string{"Check the port: it may belong to another program, such as a web page.", "Ask the server operator for the game port."}
	case f.Hello == "server_error":
		tcp.Result, tcp.Detail = "fail", "Connected to "+f.Target.String()+", but the game server refused the check."
		tcp.Advice = []string{"The server may be full or may limit connections from your address; try again later or ask the server operator."}
	default:
		tcp.Result, tcp.Detail = "fail", "Connected to "+f.Target.String()+", but the reply was not a re-psn game server's, or the connection was closed."
		tcp.Advice = []string{"Check the port: it may belong to another program, such as a web page.", "The server may limit connections from your address; ask the server operator."}
	}
	add(tcp)
	talked := tcp.Result == "pass"

	// 3. The UDP probe.
	udp := DoctorStep{ID: "udp", Title: "UDP probe (port " + port + ")"}
	switch {
	case !talked:
		udp.Result, udp.Detail = "skipped", "Not tried: the game connection has to work first."
	case f.UDP == "no_token":
		udp.Result, udp.Detail = "unknown", "Could not tell: this server answers UDP probes only after sign-in with a pass, and the doctor does not sign in."
	case f.UDP == "no_socket":
		udp.Result, udp.Detail = "unknown", "Could not tell: this computer did not let the app open a UDP socket."
		udp.Advice = []string{"Allow re-psn through this computer's firewall or security software, then run the doctor again."}
	case f.UDP == "answered":
		udp.Result, udp.Detail = "pass", "The server answered a UDP probe on port "+port+"."
	default:
		udp.Result, udp.Detail = "fail", "No answer to "+strconv.Itoa(f.Probes)+" UDP probes sent to port "+port+" over "+strconv.Itoa(int(doctorProbeWait/time.Second))+" seconds. Games need UDP for direct connections; the doctor cannot tell which of the causes below it is."
		udp.Advice = []string{"Allow re-psn and your game through this computer's firewall for UDP, not only TCP.", "Some networks, such as offices, schools and public Wi-Fi, block UDP. Try another network to compare.", "Ask the server operator whether UDP port " + port + " is open, and whether the server uses another UDP port than its TCP port.", "The server may have direct connections turned off for this game (a title in -no-peer-titles, or a title rule with peer off). It then answers no probe for it, and that is expected; ask the server operator.", "The server answers a probe only from the address the game connection came from, unless its operator allows any source. A VPN or a network with more than one way out can send UDP from another address; try without the VPN."}
	}
	if udp.Result != "skipped" {
		udp.Detail += rules
	}
	add(udp)

	// 4. The address the server sees.
	addr := DoctorStep{ID: "address", Title: "Address the server sees"}
	local := f.Local.Addr()
	seen := f.Seen
	if !seen.IsValid() && f.UDPSeen.IsValid() {
		seen = f.UDPSeen.Addr()
	}
	behindNAT, cgnat := false, false
	switch {
	case !talked:
		addr.Result, addr.Detail = "skipped", "Not tried: the game connection has to work first."
	case !seen.IsValid():
		addr.Result, addr.Detail = "unknown", "Could not tell: the server did not say which address it sees."
	case seen.IsLoopback():
		addr.Result, addr.Detail = "pass", "The server runs on this computer (it sees "+seen.String()+"). Players on other computers cannot use this address."
		addr.Advice = []string{"Give other players this computer's network address, not " + seen.String() + "."}
	case !local.IsValid() && f.InterfacesFailed:
		addr.Result, addr.Detail = "unknown", "The server sees "+me(seen)+". Could not tell whether a router is in between: this computer's own addresses could not be read."
	case local == seen || containsAddr(f.Interfaces, seen):
		switch addrKind(seen) {
		case "other":
			addr.Result, addr.Detail = "pass", "No router changes this computer's address on the way: the server sees "+me(seen)+", which is this computer's own address. Other players can reach it if this computer's firewall lets the game's UDP port in."
		case "shared":
			cgnat = true
			addr.Result, addr.Detail = "pass", "The server sees this computer's own address "+me(seen)+", in the shared range 100.64.0.0/10. That usually means a VPN overlay network (such as Tailscale) or a provider network. Only players on that same network can reach this address."
		default:
			addr.Result, addr.Detail = "pass", "The server is on this computer's local network: it sees this computer's own address "+me(seen)+". Players on other networks cannot reach this address."
		}
	default:
		behindNAT = true
		addr.Result = "warn"
		if local.IsValid() {
			addr.Detail = "Behind a router that translates addresses (NAT): this computer's own address is " + me(local) + ", but the server sees " + me(seen) + "."
		} else {
			addr.Detail = "Behind a router that translates addresses (NAT): the server sees " + me(seen) + ", which is not one of this computer's addresses."
		}
		switch addrKind(seen) {
		case "shared":
			cgnat = true
			addr.Detail += " That address is in 100.64.0.0/10, the shared range used by carrier-grade NAT and by VPN overlay networks."
		case "private":
			addr.Detail += " That is a private address, so the server is on a nearby network behind another router."
		default:
			addr.Detail += " This is normal at home. Other players reach you directly only if your router lets their game traffic in."
		}
		addr.Advice = []string{
			"If other players cannot connect to you, forward UDP port " + strconv.Itoa(gameP2PPort) + " (your game's own port, unless you set another) on your router to this computer" + ifAddr(local, me) + ". On most routers this is under Port forwarding, Virtual server or NAT; choose UDP and the same port on both sides.",
			"To see whether your internet provider also uses carrier-grade NAT, open your router's status page and find its internet (WAN) address. If it is between 100.64.0.0 and 100.127.255.255, or differs from the address the server sees, port forwarding at home will not work.",
		}
	}
	if local.IsValid() && addrKind(local) == "shared" && local != seen && talked && seen.IsValid() {
		cgnat = true
		addr.Detail += " This computer's own address " + me(local) + " is in 100.64.0.0/10. If your internet provider gave it (not a VPN), you are behind carrier-grade NAT."
	}
	if cgnat && behindNAT {
		addr.Advice = append(addr.Advice, "Behind carrier-grade NAT, port forwarding on your own router does not help. Use a server whose relay is on, or a VPN overlay network that the other players join too.")
	}
	if f.Seen.IsValid() && f.UDPSeen.IsValid() && f.Seen != f.UDPSeen.Addr() {
		addr.Detail += " UDP left from another address (" + me(f.UDPSeen.Addr()) + ") than the game connection; some games may not connect on such a network."
	}
	add(addr)

	// 5. Whether the router kept the UDP port.
	keep := DoctorStep{ID: "port", Title: "UDP port kept"}
	const symmetric = " One server cannot show whether your router gives each other player a new port (symmetric NAT), which is what stops direct connections; the doctor does not guess."
	switch {
	case f.UDP != "answered" || !talked:
		keep.Result, keep.Detail = "skipped", "Not tried: needs an answer to the UDP probe."
	case !f.Local.IsValid() || !f.UDPSeen.IsValid():
		keep.Result, keep.Detail = "unknown", "Could not tell: the port this computer sent from is not known."
	case f.UDPSeen.Port() == f.Local.Port() && !behindNAT:
		keep.Result, keep.Detail = "pass", "The server saw the same UDP port ("+strconv.Itoa(int(f.Local.Port()))+") this computer sent from."
	case !behindNAT:
		keep.Result, keep.Detail = "unknown", "The server saw UDP port "+strconv.Itoa(int(f.UDPSeen.Port()))+", not "+strconv.Itoa(int(f.Local.Port()))+", although the address is unchanged. Could not tell why."
	case f.UDPSeen.Port() == f.Local.Port():
		keep.Result, keep.Detail = "pass", "Your router kept the UDP port number ("+strconv.Itoa(int(f.Local.Port()))+") when it translated the address. That is a good sign for direct connections, not proof."+symmetric
	default:
		keep.Result, keep.Detail = "unknown", "Your router changed the UDP port number (this computer sent from "+strconv.Itoa(int(f.Local.Port()))+", the server saw "+strconv.Itoa(int(f.UDPSeen.Port()))+"). Many routers do this, and on its own it does not show whether direct connections will work."+symmetric
		keep.Advice = []string{"If other players cannot connect to you, forward the game's UDP port on your router (see above) or play on a server whose relay is on."}
	}
	if keep.Result != "skipped" {
		keep.Detail += " The doctor sends from a port of its own, not your game's."
	}
	add(keep)

	// 6. The relay.
	relay := DoctorStep{ID: "relay", Title: "Server relay"}
	switch {
	case !talked:
		relay.Result, relay.Detail = "skipped", "Not tried: the game connection has to work first."
	case f.Relay:
		relay.Result, relay.Detail = "pass", "The server says its relay is on: players who cannot reach each other directly can send game traffic through it. The server can still turn it off for a game."
	default:
		relay.Detail = "The server says its relay is off: players must reach each other directly."
		relay.Result = "pass"
		if behindNAT || addr.Result != "pass" {
			relay.Result = "warn"
			relay.Advice = []string{"If you cannot join other players, ask the server operator whether the relay can be turned on, or use a server whose relay is on."}
		}
	}
	if relay.Result != "skipped" {
		relay.Detail += rules
	}
	add(relay)

	// The summary names the worst result.
	worst, first := "pass", ""
	for _, st := range d.Steps {
		if resultRank[st.Result] > resultRank[worst] {
			worst, first = st.Result, st.Title
		}
	}
	d.Result = worst
	switch worst {
	case "fail":
		d.Summary = "Found a problem at \"" + first + "\". See what to try under it."
	case "warn":
		d.Summary = "The game server is reachable. Some results may stop other players from reaching you; see what to try."
	case "unknown":
		d.Summary = "The game server is reachable. Some things could not be told."
	default:
		d.Summary = "No problem found on the way to this server. The doctor cannot test a connection to another player."
	}
	return d
}

func addrList(a []netip.Addr) string {
	out := make([]string, 0, len(a))
	for _, x := range a {
		out = append(out, x.String())
	}
	return strings.Join(out, ", ")
}

func containsAddr(list []netip.Addr, a netip.Addr) bool {
	for _, x := range list {
		if x == a {
			return true
		}
	}
	return false
}

func ifAddr(a netip.Addr, me func(netip.Addr) string) string {
	if !a.IsValid() {
		return ""
	}
	return " (" + me(a) + ")"
}

func rttWords(d time.Duration) string {
	ms := d.Round(time.Millisecond).Milliseconds()
	if ms <= 0 {
		return ""
	}
	return " in " + strconv.FormatInt(ms, 10) + " ms"
}

// gatherDoctor measures one server: a name lookup, one TCP game connection with HELLO, and UDP probes sent from a
// socket of the app's own. It reads this computer's interface addresses from list and contacts nothing else.
func gatherDoctor(ctx context.Context, server, title string, list addrLister) doctorFacts {
	f := doctorFacts{Server: server, Title: title}
	host, portText, err := net.SplitHostPort(server)
	port, perr := strconv.ParseUint(portText, 10, 16)
	if err != nil || perr != nil || host == "" || port == 0 {
		f.BadAddress = true
		return f
	}
	f.Host, f.Port = host, uint16(port)
	if ip, err := netip.ParseAddr(host); err == nil {
		f.Literal, f.Resolved = true, []netip.Addr{ip.Unmap()}
	} else {
		lctx, cancel := context.WithTimeout(ctx, doctorLookupWait)
		found, err := net.DefaultResolver.LookupNetIP(lctx, "ip", host)
		cancel()
		if err != nil {
			var dns *net.DNSError
			switch {
			case errors.As(err, &dns) && dns.IsNotFound:
				f.LookupErr = "not_found"
			case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &dns) && dns.IsTimeout:
				f.LookupErr = "timeout"
			default:
				f.LookupErr = "failed"
			}
			return f
		}
		for _, a := range found {
			if len(f.Resolved) < 8 {
				f.Resolved = append(f.Resolved, a.Unmap())
			}
		}
	}
	for _, a := range f.Resolved {
		if a.Is4() {
			f.Target = netip.AddrPortFrom(a, f.Port)
			break
		}
	}
	if !f.Target.IsValid() {
		return f
	}

	// This computer's address towards the server: a connected UDP socket picks it from the routing table and sends nothing.
	if probe, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(f.Target)); err == nil {
		if a, ok := probe.LocalAddr().(*net.UDPAddr); ok {
			f.Local = netip.AddrPortFrom(a.AddrPort().Addr().Unmap(), 0)
		}
		probe.Close()
	}
	if ips, err := list(); err != nil {
		f.InterfacesFailed = true
	} else {
		for _, ip := range ips {
			if a, ok := netip.AddrFromSlice(ip); ok {
				f.Interfaces = append(f.Interfaces, a.Unmap())
			}
		}
	}

	// The UDP socket the probes leave from. It is open before HELLO so HELLO can name its port.
	uc, uerr := net.ListenUDP("udp4", &net.UDPAddr{})
	if uerr == nil {
		defer uc.Close()
		if a, ok := uc.LocalAddr().(*net.UDPAddr); ok && f.Local.Addr().IsValid() {
			f.Local = netip.AddrPortFrom(f.Local.Addr(), uint16(a.Port))
		}
	}

	dctx, cancel := context.WithTimeout(ctx, doctorDialWait)
	c, err := client.Dial(dctx, f.Target.String())
	cancel()
	if err != nil {
		f.Dial = failureKind(err, server)
		return f
	}
	defer c.Close()
	f.Dial = "ok"
	name, err := doctorName()
	if err != nil {
		f.Hello = "not_game"
		return f
	}
	hctx, cancel := context.WithTimeout(ctx, doctorHelloWait)
	start := time.Now()
	var p2p uint16
	if uerr == nil {
		p2p = f.Local.Port()
	}
	comm := title
	if comm == "" {
		comm = doctorTitle
	}
	ack, err := c.Hello(hctx, client.Hello{CommID: comm, OnlineID: name, P2PPort: p2p})
	cancel()
	var se *client.ServerError
	switch {
	case err == nil:
		f.Hello, f.RTT = "ok", time.Since(start)
	case errors.Is(err, context.DeadlineExceeded):
		f.Hello = "timeout"
		return f
	case errors.As(err, &se):
		f.Hello = "server_error"
		return f
	default:
		f.Hello = "not_game"
		return f
	}
	if ack.PublicIP.IsValid() && !ack.PublicIP.IsUnspecified() {
		f.Seen = ack.PublicIP
	}
	f.Relay, f.PassNeeded, f.NoToken = ack.Relay(), ack.PassRequired(), ack.Token == 0
	switch {
	case uerr != nil:
		f.UDP = "no_socket"
	case f.NoToken:
		f.UDP = "no_token"
	default:
		f.UDP, f.UDPSeen, f.Probes = probeUDP(ctx, uc, f.Target, ack.UserID, ack.Token, f.Local.Addr())
	}
	return f
}

// probeUDP sends PROBE datagrams until a PROBE_REPLY from the server's address and the port the probes went to arrives,
// or doctorProbeWait passes. A reply from any other address or port is ignored, so another program cannot answer for the
// server.
func probeUDP(ctx context.Context, uc *net.UDPConn, to netip.AddrPort, user, token uint32, local netip.Addr) (string, netip.AddrPort, int) {
	pkt := make([]byte, 17)
	copy(pkt, "PSNR")
	pkt[4] = 0x01
	binary.BigEndian.PutUint32(pkt[5:], user)
	binary.BigEndian.PutUint32(pkt[9:], token)
	if local.Is4() {
		b := local.As4()
		copy(pkt[13:], b[:])
	}
	end := time.Now().Add(doctorProbeWait)
	if dl, ok := ctx.Deadline(); ok && dl.Before(end) {
		end = dl
	}
	buf := make([]byte, 64)
	sent := 0
	for time.Now().Before(end) && ctx.Err() == nil {
		if _, err := uc.WriteToUDPAddrPort(pkt, to); err == nil {
			sent++
		}
		next := time.Now().Add(doctorProbeEvery)
		if next.After(end) {
			next = end
		}
		uc.SetReadDeadline(next)
		for {
			n, from, err := uc.ReadFromUDPAddrPort(buf)
			if err != nil {
				break
			}
			if netip.AddrPortFrom(from.Addr().Unmap(), from.Port()) != to || n < 11 || string(buf[:4]) != "PSNR" || buf[4] != 0x81 {
				continue
			}
			seen := netip.AddrPortFrom(netip.AddrFrom4([4]byte(buf[5:9])), binary.BigEndian.Uint16(buf[9:11]))
			return "answered", seen, sent
		}
	}
	return "no_answer", netip.AddrPort{}, sent
}

// doctorName is "doctor-" and 8 random hex digits (15 bytes), so it never takes the player's own name.
func doctorName() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "doctor-" + hex.EncodeToString(b[:]), nil
}
