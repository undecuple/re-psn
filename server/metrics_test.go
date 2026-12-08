package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func metricsGet(t *testing.T, s *Server, method, path, auth string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, req)
	return w
}

// TestMetricsOffByDefault: without -metrics, /metrics is an unknown path: 404 once the token check passes, 401 before.
func TestMetricsOffByDefault(t *testing.T) {
	s := NewServer(10, false)
	if s.metrics {
		t.Fatal("a new server has metrics on")
	}
	if got := statusCode(s, "/metrics", ""); got != http.StatusNotFound {
		t.Errorf("off, no token configured: got %d, want 404", got)
	}
	s.httpToken = "sesame"
	if got := statusCode(s, "/metrics", "Bearer sesame"); got != http.StatusNotFound {
		t.Errorf("off, right token: got %d, want 404", got)
	}
	if got := statusCode(s, "/metrics", ""); got != http.StatusUnauthorized {
		t.Errorf("off, no token: got %d, want 401", got)
	}
	s.publicRooms = true
	if got := statusCode(s, "/metrics", ""); got != http.StatusUnauthorized {
		t.Errorf("off, public rooms on, no token: got %d, want 401", got)
	}
}

// TestMetricsTokenLikeStats: with -metrics on, every way of asking gets the same answer for /metrics as for /api/stats.
func TestMetricsTokenLikeStats(t *testing.T) {
	s := NewServer(10, false)
	s.metrics = true
	for _, token := range []string{"", "sesame"} {
		for _, public := range []bool{false, true} {
			s.httpToken, s.publicRooms = token, public
			for _, c := range []struct{ query, auth string }{
				{"", ""},
				{"", "Bearer sesame"},
				{"", "Bearer wrong"},
				{"", "Basic sesame"},
				{"", "Bearer "},
				{"?token=sesame", ""},
				{"?token=wrong", ""},
				{"?token=", ""},
				{"?token=wrong", "Bearer sesame"},
				{"?token=sesame", "Bearer wrong"},
			} {
				stats := statusCode(s, "/api/stats"+c.query, c.auth)
				metrics := statusCode(s, "/metrics"+c.query, c.auth)
				if stats != metrics {
					t.Errorf("token %q public %v query %q auth %q: /metrics %d, /api/stats %d", token, public, c.query, c.auth, metrics, stats)
				}
				if token == "" && metrics != http.StatusOK {
					t.Errorf("no token configured: /metrics %d", metrics)
				}
			}
		}
	}
	s.httpToken = "sesame"
	for _, p := range []string{"/metrics/", "/metricsX", "//metrics", "/api/../metrics"} {
		if got := statusCode(s, p, ""); got != http.StatusUnauthorized {
			t.Errorf("%s without token: got %d, want 401", p, got)
		}
	}
}

func TestMetricsMethodsAndHeaders(t *testing.T) {
	s := NewServer(10, false)
	s.metrics = true
	w := metricsGet(t, s, "GET", "/metrics", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != metricsContentType ||
		w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() == 0 {
		t.Errorf("GET: %d %v %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	w = metricsGet(t, s, "HEAD", "/metrics", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != metricsContentType || w.Body.Len() != 0 {
		t.Errorf("HEAD: %d %v %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		w = metricsGet(t, s, m, "/metrics", "")
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d Allow %q", m, w.Code, w.Header().Get("Allow"))
		}
	}
}

var (
	metricName  = regexp.MustCompile(`^re_psn_[a-z0-9_]+$`)
	metricLabel = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\\n]|\\.)*)"$`)
	metricLine  = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(?:\{([^}]*)\})? (\S+)$`)
)

// sample is one parsed sample line.
type sample struct {
	name   string
	labels map[string]string
	value  float64
}

// parseMetrics checks body against the text exposition format as /metrics writes it: HELP then TYPE once per family,
// before its samples, which follow together; counters end in _total; every name has the re_psn_ prefix; every value
// is a number. It returns the samples in order and the type of each family.
func parseMetrics(t *testing.T, body string) ([]sample, map[string]string) {
	t.Helper()
	if !strings.HasSuffix(body, "\n") {
		t.Fatal("the body does not end in a newline")
	}
	help, types := map[string]bool{}, map[string]string{}
	var out []sample
	current := ""
	done := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		n := i + 1
		switch {
		case strings.HasPrefix(line, "# HELP "):
			f := strings.SplitN(strings.TrimPrefix(line, "# HELP "), " ", 2)
			if len(f) != 2 || f[1] == "" || !metricName.MatchString(f[0]) || help[f[0]] {
				t.Fatalf("line %d: bad or repeated HELP: %q", n, line)
			}
			if current != "" {
				done[current] = true
			}
			help[f[0]], current = true, f[0]
		case strings.HasPrefix(line, "# TYPE "):
			f := strings.Fields(strings.TrimPrefix(line, "# TYPE "))
			if len(f) != 2 || f[0] != current || types[f[0]] != "" || (f[1] != "counter" && f[1] != "gauge") {
				t.Fatalf("line %d: bad TYPE, or not right after its HELP: %q", n, line)
			}
			if f[1] == "counter" && !strings.HasSuffix(f[0], "_total") {
				t.Errorf("line %d: counter %s does not end in _total", n, f[0])
			}
			if f[1] == "gauge" && strings.HasSuffix(f[0], "_total") {
				t.Errorf("line %d: gauge %s ends in _total", n, f[0])
			}
			types[f[0]] = f[1]
		case strings.HasPrefix(line, "#") || line == "":
			t.Fatalf("line %d: unexpected %q", n, line)
		default:
			m := metricLine.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("line %d: not a sample: %q", n, line)
			}
			if m[1] != current || types[current] == "" || done[m[1]] {
				t.Fatalf("line %d: sample of %s outside its family (HELP and TYPE first, samples together)", n, m[1])
			}
			v, err := strconv.ParseFloat(m[3], 64)
			if err != nil {
				t.Fatalf("line %d: value %q: %v", n, m[3], err)
			}
			sm := sample{name: m[1], labels: map[string]string{}, value: v}
			if m[2] != "" {
				for _, l := range strings.Split(m[2], ",") {
					lm := metricLabel.FindStringSubmatch(l)
					if lm == nil {
						t.Fatalf("line %d: bad label %q", n, l)
					}
					if _, dup := sm.labels[lm[1]]; dup {
						t.Fatalf("line %d: label %s twice", n, lm[1])
					}
					sm.labels[lm[1]] = lm[2]
				}
			}
			out = append(out, sm)
		}
	}
	for f := range help {
		if types[f] == "" {
			t.Errorf("family %s has HELP but no TYPE", f)
		}
	}
	seen := map[string]bool{}
	for _, sm := range out {
		var keys []string
		for k := range sm.labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		key := sm.name
		for _, k := range keys {
			key += "," + k + "=" + sm.labels[k]
		}
		if seen[key] {
			t.Errorf("sample %s twice", key)
		}
		seen[key] = true
	}
	for f := range types {
		if !slices.ContainsFunc(out, func(sm sample) bool { return sm.name == f }) {
			t.Errorf("family %s has no sample", f)
		}
	}
	return out, types
}

// busyServer is a server with players, a public and an invite-only room, a relay stream and every counter set to a
// value of its own, so a mix-up between two of them shows.
func busyServer(t *testing.T) (*Server, uint64) {
	s := NewServer(10, false)
	s.metrics = true
	s.relay = true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go s.Serve(ln)
	addr := ln.Addr().String()
	a := dial(t, addr, "NPWR00001_00", "alice", 3658)
	b := dial(t, addr, "NPWR00001_00", "bob", 3659)
	dial(t, addr, "NPWR00002_00", "carol", 3660)
	roomOf(t, a)
	room := roomOf(t, b)
	if _, code := setAccess(b, room, accessCode).access(t); code == "" {
		t.Fatal("no room code")
	}
	s.mu.Lock()
	ls := &liveStream{}
	s.live[ls] = struct{}{}
	s.mu.Unlock()
	t.Cleanup(func() { s.mu.Lock(); delete(s.live, ls); s.mu.Unlock() })
	atomic.StoreUint64(&s.relayed, 1001)
	atomic.StoreUint64(&s.relayThrottled, 1002)
	atomic.StoreUint64(&s.relayDropped, 1003)
	atomic.StoreUint64(&s.refusedTotal, 11)
	atomic.StoreUint64(&s.refusedConns, 12)
	atomic.StoreUint64(&s.refusedReqRate, 13)
	for i, c := range []*atomic.Uint64{&s.udpDrops.rateLimit, &s.udpDrops.sourceCapacity, &s.udpDrops.malformed,
		&s.udpDrops.unauthorized, &s.udpDrops.sourceMismatch, &s.udpDrops.relayDisabled, &s.udpDrops.writeError,
		&s.udpDrops.discoverRefused, &s.udpDrops.relayNoPass, &s.udpDrops.relayRate} {
		c.Store(uint64(101 + i))
	}
	return s, room
}

// TestMetricsFormat: the output parses as the text format, every family with HELP and TYPE.
func TestMetricsFormat(t *testing.T) {
	s, _ := busyServer(t)
	samples, types := parseMetrics(t, metricsGet(t, s, "GET", "/metrics", "").Body.String())
	want := map[string]string{
		"re_psn_start_time_seconds": "gauge", "re_psn_relay_enabled": "gauge", "re_psn_connections_open": "gauge",
		"re_psn_players": "gauge", "re_psn_players_udp_verified": "gauge", "re_psn_rooms": "gauge", "re_psn_relay_streams": "gauge",
		"re_psn_connections_accepted_total": "counter", "re_psn_tcp_refusals_total": "counter", "re_psn_udp_drops_total": "counter",
		"re_psn_relay_bytes_total": "counter", "re_psn_relay_throttled_bytes_total": "counter", "re_psn_relay_dropped_bytes_total": "counter",
	}
	if len(types) != len(want) {
		t.Errorf("families %v, want %v", types, want)
	}
	for f, typ := range want {
		if types[f] != typ {
			t.Errorf("%s: type %q, want %q", f, types[f], typ)
		}
	}
	if len(samples) != len(want)-3+2+3+10 {
		t.Errorf("%d samples", len(samples))
	}
	// an empty server parses too
	parseMetrics(t, string(metricsText(NewServer(1, false).snapshot())))
}

// TestMetricsLabelsFromFixedLists: no label name or value outside the fixed lists, and nothing that names a player, an
// address, a room, a title or a token anywhere in the body.
func TestMetricsLabelsFromFixedLists(t *testing.T) {
	s, _ := busyServer(t)
	s.httpToken = "sesame-metrics-token"
	body := metricsGet(t, s, "GET", "/metrics", "Bearer sesame-metrics-token").Body.String()
	samples, _ := parseMetrics(t, body)
	byFamily := map[string]map[string]bool{}
	for _, sm := range samples {
		if byFamily[sm.name] == nil {
			byFamily[sm.name] = map[string]bool{}
		}
		for k, v := range sm.labels {
			allowed, ok := metricsLabelValues[k]
			if !ok {
				t.Errorf("%s: label %s is not in the fixed list", sm.name, k)
			} else if !slices.Contains(allowed, v) {
				t.Errorf("%s: %s=%q is not an allowed value", sm.name, k, v)
			}
			byFamily[sm.name][k+"="+v] = true
		}
	}
	for f, n := range map[string]int{"re_psn_rooms": len(metricsRoomVisibility), "re_psn_tcp_refusals_total": len(metricsTCPReasons),
		"re_psn_udp_drops_total": len(metricsUDPReasons)} {
		if len(byFamily[f]) != n {
			t.Errorf("%s: %d label values, want %d", f, len(byFamily[f]), n)
		}
	}
	s.mu.Lock()
	var code string
	for c := range s.byCode {
		code = c
	}
	s.mu.Unlock()
	for _, bad := range []string{"alice", "bob", "carol", "127.0.0.1", "NPWR", "sesame", code, "token"} {
		if bad != "" && strings.Contains(body, bad) {
			t.Errorf("/metrics holds %q:\n%s", bad, body)
		}
	}
}

// TestMetricsMatchStats: for the same state, every value /metrics shares with /api/stats is the same.
func TestMetricsMatchStats(t *testing.T) {
	s, _ := busyServer(t)
	var st struct {
		Clients         uint64       `json:"clients"`
		Connections     uint64       `json:"connections_total"`
		Rooms           []roomJSON   `json:"rooms"`
		Unlisted        uint64       `json:"unlisted_rooms"`
		VerifiedPlayers uint64       `json:"verified_players"`
		UDPDrops        udpDropStats `json:"udp_drops"`
		Relay           bool         `json:"relay"`
		RelayBytes      uint64       `json:"relay_bytes"`
		Throttled       uint64       `json:"relay_throttled_bytes"`
		Dropped         uint64       `json:"relay_dropped_bytes"`
		TCPRefusals     refusalsJSON `json:"tcp_refusals"`
	}
	if err := json.NewDecoder(metricsGet(t, s, "GET", "/api/stats", "").Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	samples, _ := parseMetrics(t, metricsGet(t, s, "GET", "/metrics", "").Body.String())
	got := map[string]uint64{}
	for _, sm := range samples {
		key := sm.name
		for k, v := range sm.labels {
			key += "{" + k + "=" + v + "}"
		}
		got[key] = uint64(sm.value)
	}
	relay := uint64(0)
	if st.Relay {
		relay = 1
	}
	s.mu.Lock()
	open, started := s.openConns, s.started.Unix()
	s.mu.Unlock()
	want := map[string]uint64{
		"re_psn_start_time_seconds":                            uint64(started),
		"re_psn_relay_enabled":                                 relay,
		"re_psn_connections_open":                              uint64(open),
		"re_psn_players":                                       st.Clients,
		"re_psn_players_udp_verified":                          st.VerifiedPlayers,
		"re_psn_rooms{visibility=public}":                      uint64(len(st.Rooms)),
		"re_psn_rooms{visibility=invite_only}":                 st.Unlisted,
		"re_psn_relay_streams":                                 1,
		"re_psn_connections_accepted_total":                    st.Connections,
		"re_psn_tcp_refusals_total{reason=max_conns}":          st.TCPRefusals.Conns,
		"re_psn_tcp_refusals_total{reason=max_conns_per_addr}": st.TCPRefusals.ConnsPerAddr,
		"re_psn_tcp_refusals_total{reason=max_req_rate}":       st.TCPRefusals.ReqRate,
		"re_psn_relay_bytes_total":                             st.RelayBytes,
		"re_psn_relay_throttled_bytes_total":                   st.Throttled,
		"re_psn_relay_dropped_bytes_total":                     st.Dropped,
	}
	var drops map[string]uint64
	j, _ := json.Marshal(st.UDPDrops)
	json.Unmarshal(j, &drops)
	if len(drops) != len(metricsUDPReasons) {
		t.Fatalf("udp_drops has %d fields, /metrics knows %d reasons", len(drops), len(metricsUDPReasons))
	}
	for k, v := range drops {
		want["re_psn_udp_drops_total{reason="+k+"}"] = v
	}
	if len(got) != len(want) {
		t.Errorf("%d samples, want %d", len(got), len(want))
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %d (present %v), want %d", k, g, ok, v)
		}
	}
	// the state is what busyServer made, so the comparison above is not between two zeros
	if st.Clients != 3 || open != 3 || len(st.Rooms) != 1 || st.Unlisted != 1 || st.Connections != 3 || st.RelayBytes != 1001 ||
		st.TCPRefusals.ConnsPerAddr != 12 || st.UDPDrops.RelayRate != 110 || !st.Relay {
		t.Errorf("unexpected state: %+v", st)
	}
}

// TestMetricsFlagAndVariable: -metrics and RE_PSN_METRICS turn /metrics on in the real server, behind the token.
func TestMetricsFlagAndVariable(t *testing.T) {
	for _, c := range []struct {
		name      string
		env, args func(addr string) []string
	}{
		{"flag", nil, func(a string) []string { return []string{"-http", a, "-http-token", "s3cret-test", "-metrics"} }},
		{"variable", func(a string) []string {
			return []string{"RE_PSN_HTTP=" + a, "RE_PSN_HTTP_TOKEN=s3cret-test", "RE_PSN_METRICS=true"}
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			addr := freePort(t)
			var env, args []string
			if c.env != nil {
				env = c.env(addr)
			}
			if c.args != nil {
				args = c.args(addr)
			}
			_, log := startMain(t, env, args...)
			if !strings.Contains(log, "metrics=true") {
				t.Errorf("the status page line does not say metrics=true:\n%s", log)
			}
			cl := http.Client{Timeout: 5 * time.Second}
			resp, err := cl.Get("http://" + addr + "/metrics")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("no token: %s, want 401", resp.Status)
			}
			req, _ := http.NewRequest("GET", "http://"+addr+"/metrics", nil)
			req.Header.Set("Authorization", "Bearer s3cret-test")
			resp, err = cl.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("/metrics: %s", resp.Status)
			}
			parseMetrics(t, string(body))
		})
	}
}

// TestMetricsRequiresStatusListener: -metrics without -http stops the server at start.
func TestMetricsRequiresStatusListener(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server in a subprocess")
	}
	for _, c := range []struct {
		name string
		args string
		env  []string
	}{
		{"flag", "-metrics", nil},
		{"variable", "", []string{"RE_PSN_METRICS=true"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainProcess$")
			cmd.Env = append(cleanEnv(), "RE_PSN_TEST_MAIN=1", "RE_PSN_TEST_ARGS="+c.args, "RE_PSN_ADDR=127.0.0.1:0")
			cmd.Env = append(cmd.Env, c.env...)
			out, err := cmd.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 1 || !strings.Contains(string(out), "-metrics needs -http") ||
				strings.Contains(string(out), "msg=started") {
				t.Fatalf("want startup refusal with exit 1, got %v:\n%s", err, out)
			}
		})
	}
}
