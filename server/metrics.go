package main

// /metrics: the aggregate part of /api/stats in the Prometheus text exposition format (version 0.0.4), written by hand
// so the server keeps no dependency. It is off unless -metrics is set, and served on the -http listener behind the same
// token as /api/stats. Every value is read into the shared status snapshot, so a value that /api/stats also reports is the
// same in a scrape and /api/stats in the same second; open connections, relay streams and the counters in metricsCounts are
// read there too but are not in the JSON. Labels take values from the fixed lists below only: no name, address, room, title, code or token is ever a label.

import (
	"bytes"
	"net/http"
	"strconv"
)

const metricsContentType = "text/plain; version=0.0.4; charset=utf-8"

// The label values /metrics may use, by label name. TestMetricsLabelsFromFixedLists checks every label against them.
var (
	metricsRoomVisibility = []string{"public", "invite_only"}
	metricsUDPReasons     = []string{"rate_limit", "source_capacity", "malformed", "unauthorized", "source_mismatch",
		"relay_disabled", "write_error", "discover_refused", "relay_no_pass", "relay_rate"}
	// The first three are tcp_refusals in /api/stats; the rest are counted for /metrics only (metricsCounts).
	metricsTCPReasons = []string{"max_conns", "max_conns_per_addr", "max_req_rate",
		"banned", "proxy_header", "pass_max_unauth_conns", "pass_max_unauth_per_addr", "sign_in_timeout"}
)

// metricsLabelValues maps each label name /metrics uses to the values it may take.
var metricsLabelValues = map[string][]string{
	"visibility": metricsRoomVisibility,
	"reason":     append(append([]string{}, metricsTCPReasons...), metricsUDPReasons...),
}

type metricsWriter struct{ b bytes.Buffer }

// family writes the HELP and TYPE lines of one metric family.
func (m *metricsWriter) family(name, typ, help string) {
	m.b.WriteString("# HELP " + name + " " + help + "\n# TYPE " + name + " " + typ + "\n")
}

// sample writes one sample; label is "" or name="value" from the fixed lists above.
func (m *metricsWriter) sample(name, label string, v uint64) {
	m.b.WriteString(name)
	if label != "" {
		m.b.WriteString("{" + label + "}")
	}
	m.b.WriteString(" " + strconv.FormatUint(v, 10) + "\n")
}

func (m *metricsWriter) one(name, typ, help string, v uint64) {
	m.family(name, typ, help)
	m.sample(name, "", v)
}

func count(n int) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

// metricsText renders st, the status snapshot, in the text format.
func metricsText(st statsJSON) []byte {
	var m metricsWriter
	relay := uint64(0)
	if st.Relay {
		relay = 1
	}
	m.one("re_psn_start_time_seconds", "gauge", "Time the server started, in seconds since the Unix epoch.", uint64(st.started.Unix()))
	m.one("re_psn_relay_enabled", "gauge", "1 when -relay is on, else 0.", relay)
	m.one("re_psn_connections_open", "gauge", "Open TCP connections on the game port, players and relay legs.", count(st.openConns))
	m.one("re_psn_players", "gauge", "Connected players (clients in /api/stats).", count(st.Clients))
	m.one("re_psn_players_udp_verified", "gauge", "Connected players whose UDP probe the server accepted (verified_players in /api/stats).", count(st.VerifiedPlayers))
	m.family("re_psn_rooms", "gauge", "Open rooms by visibility: public rooms are listed, invite-only rooms only counted.")
	m.sample("re_psn_rooms", `visibility="public"`, count(len(st.Rooms)))
	m.sample("re_psn_rooms", `visibility="invite_only"`, count(st.Unlisted))
	m.one("re_psn_relay_streams", "gauge", "Relay streams from their offer to the end of their splice.", count(st.relayStreams))

	m.one("re_psn_connections_accepted_total", "counter", "TCP connections accepted on the game port since start (connections_total in /api/stats).", st.Connections)
	m.family("re_psn_tcp_refusals_total", "counter", "TCP connections refused or closed since start, by reason: -max-conns, -max-conns-per-addr and -max-req-rate (tcp_refusals in /api/stats); a banned address (banned), no valid PROXY header from a trusted proxy (proxy_header), -pass-max-unauth-conns and -pass-max-unauth-per-addr, and no sign-in within the sign-in time under -require-pass connect (sign_in_timeout).")
	r, x := st.TCPRefusals, st.extra
	for i, v := range []uint64{r.Conns, r.ConnsPerAddr, r.ReqRate, x.refusedBanned, x.refusedProxy, x.refusedUnauth, x.refusedUnauthAddr, x.signInTimeouts} {
		m.sample("re_psn_tcp_refusals_total", `reason="`+metricsTCPReasons[i]+`"`, v)
	}
	m.one("re_psn_requests_refused_before_sign_in_total", "counter", "Requests refused with a pass error since start because their connection had not signed in yet under -require-pass connect; the connection stays open.", x.preAuthRefused)
	m.family("re_psn_udp_drops_total", "counter", "UDP datagrams dropped since start, and replies that failed (udp_drops in /api/stats): probes and relay packets, refused LAN DISCOVER requests (discover_refused), and probe replies, DISCOVER replies or relay forwards whose write failed (write_error).")
	d := st.UDPDrops
	for i, v := range []uint64{d.RateLimit, d.SourceCapacity, d.Malformed, d.Unauthorized, d.SourceMismatch,
		d.RelayDisabled, d.WriteError, d.DiscoverRefused, d.RelayNoPass, d.RelayRate} {
		m.sample("re_psn_udp_drops_total", `reason="`+metricsUDPReasons[i]+`"`, v)
	}
	m.one("re_psn_udp_probes_accepted_total", "counter", "UDP probes the server accepted since start, recording the player's UDP endpoint; a reply whose write then failed is also counted as write_error in re_psn_udp_drops_total.", x.udpProbesAccepted)
	m.one("re_psn_relay_bytes_total", "counter", "Payload bytes the relay carried since start, streams and datagrams (relay_bytes in /api/stats).", st.RelayBytes)
	m.one("re_psn_relay_datagrams_total", "counter", "Datagrams the relay forwarded since start; their payload is counted in re_psn_relay_bytes_total.", x.relayedDatagrams)
	m.one("re_psn_relay_throttled_bytes_total", "counter", "Relay stream bytes a rate cap held back before passing them on (relay_throttled_bytes in /api/stats).", st.RelayThrottledBytes)
	m.one("re_psn_relay_dropped_bytes_total", "counter", "Relayed datagram payload bytes a rate cap dropped (relay_dropped_bytes in /api/stats).", st.RelayDroppedBytes)
	return m.b.Bytes()
}

// serveMetrics answers /metrics; the token was checked before it is reached.
func (s *Server) serveMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", metricsContentType)
	if r.Method == http.MethodGet {
		w.Write(metricsText(s.statsView()))
	}
}
