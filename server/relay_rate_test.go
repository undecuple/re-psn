package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestByteBucket(t *testing.T) {
	now := time.Now()
	b := newByteBucket(1000)
	b.last = now
	if d := b.reserve(1000, now); d != 0 {
		t.Fatalf("a full bucket made a burst of one second's worth wait %v", d)
	}
	if d := b.reserve(500, now); d != 500*time.Millisecond {
		t.Fatalf("500 bytes over an empty 1000 B/s bucket wait %v, want 500ms", d)
	}
	if d := b.reserve(500, now); d != time.Second {
		t.Fatalf("the next 500 bytes wait %v, want 1s (behind the first)", d)
	}
	// refills at the rate, never above one second's worth
	b = newByteBucket(1000)
	b.last = now
	if !b.allow(1000, now) || b.allow(1, now) {
		t.Fatal("allow: a full bucket holds exactly one second's worth")
	}
	if !b.allow(250, now.Add(250*time.Millisecond)) || b.allow(1, now.Add(250*time.Millisecond)) {
		t.Fatal("allow: 250 ms refills 250 bytes")
	}
	if !b.allow(1000, now.Add(time.Hour)) || b.allow(1, now.Add(time.Hour)) {
		t.Fatal("allow: a long quiet spell refills one second's worth and no more")
	}
	if b.allow(1001, now.Add(2*time.Hour)) {
		t.Fatal("allow: a request larger than the burst passed")
	}
	b.refund(300)
	if !b.allow(300, now.Add(2*time.Hour)) {
		t.Fatal("refund did not give the bytes back")
	}
	// 0 and below are no limit; a nil bucket lets everything through
	if newByteBucket(0) != nil || newByteBucket(-1) != nil {
		t.Fatal("a rate of 0 or less made a bucket")
	}
	var none *byteBucket
	if none.reserve(1<<30, now) != 0 || !none.allow(1<<30, now) {
		t.Fatal("a nil bucket limited something")
	}
	none.refund(1)
}

func TestRelayChunk(t *testing.T) {
	s := NewServer(10, false)
	s.setRelayRates(0, 0)
	if n := s.relayChunk(32 * 1024); n != 32*1024 {
		t.Fatalf("no caps: chunk %d", n)
	}
	s.setRelayRates(5000, 9000)
	if n := s.relayChunk(32 * 1024); n != 5000 {
		t.Fatalf("per-stream 5000: chunk %d", n)
	}
	s.setRelayRates(0, 700)
	if n := s.relayChunk(32 * 1024); n != 700 {
		t.Fatalf("total 700: chunk %d", n)
	}
}

// splicedOn starts a splice on s and returns the players' ends.
func splicedOn(t *testing.T, s *Server, quit chan struct{}) (net.Conn, net.Conn, chan struct{}) {
	ca, sa := tcpPair(t)
	cb, sb := tcpPair(t)
	done := make(chan struct{})
	go func() { s.splice(sa, sb, quit); close(done) }()
	return ca, cb, done
}

// sendThrough writes n bytes into from and returns how long until all of them came out of to.
func sendThrough(t *testing.T, from, to net.Conn, n int) time.Duration {
	t.Helper()
	start := time.Now()
	go from.Write(bytes.Repeat([]byte{'x'}, n))
	to.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(to, make([]byte, n)); err != nil {
		t.Fatalf("read %d bytes: %v", n, err)
	}
	return time.Since(start)
}

// A stream above -relay-rate is slowed to it: one second's worth goes at once, the rest at the rate. 0 is no limit.
func TestSpliceRelayRate(t *testing.T) {
	t.Run("capped", func(t *testing.T) {
		s := NewServer(10, false)
		s.setRelayRates(40000, 0)
		ca, cb, _ := splicedOn(t, s, nil)
		d := sendThrough(t, ca, cb, 60000) // 40000 at once, 20000 more at 40000 B/s: 0.5 s
		if d < 400*time.Millisecond {
			t.Fatalf("60000 bytes at a 40000 B/s cap took %v, want about 500ms", d)
		}
		if n := atomic.LoadUint64(&s.relayThrottled); n == 0 || n > 60000 {
			t.Fatalf("relayThrottled %d, want between 1 and 60000", n)
		}
		// The relay adds to the counter after its write returns, so the reader can have every byte first.
		waitFor(t, "relayed to reach 60000", func() bool { return atomic.LoadUint64(&s.relayed) == 60000 })
	})
	t.Run("unlimited", func(t *testing.T) {
		s := NewServer(10, false)
		s.setRelayRates(0, 0)
		ca, cb, _ := splicedOn(t, s, nil)
		if d := sendThrough(t, ca, cb, 200000); d > 300*time.Millisecond {
			t.Fatalf("200000 bytes with no cap took %v", d)
		}
		if n := atomic.LoadUint64(&s.relayThrottled); n != 0 {
			t.Fatalf("relayThrottled %d with no cap", n)
		}
	})
}

// -relay-rate-total is shared: two streams that would each fit under it alone are slowed together.
func TestSpliceRelayRateTotalShared(t *testing.T) {
	s := NewServer(10, false)
	s.setRelayRates(0, 40000)
	ca1, cb1, _ := splicedOn(t, s, nil)
	ca2, cb2, _ := splicedOn(t, s, nil)
	start := time.Now()
	var wg sync.WaitGroup
	for _, p := range [][2]net.Conn{{ca1, cb1}, {ca2, cb2}} {
		wg.Add(1)
		go func(from, to net.Conn) {
			defer wg.Done()
			sendThrough(t, from, to, 30000) // alone, under the 40000 burst
		}(p[0], p[1])
	}
	wg.Wait()
	if d := time.Since(start); d < 350*time.Millisecond { // 60000 against 40000 at once and 40000 B/s: 0.5 s
		t.Fatalf("two 30000-byte streams under a shared 40000 B/s cap took %v, want about 500ms", d)
	}
	if atomic.LoadUint64(&s.relayThrottled) == 0 {
		t.Fatal("nothing counted as throttled")
	}
}

// A stream that is cut while a cap holds it back stops waiting at once.
func TestSpliceRelayRateQuit(t *testing.T) {
	s := NewServer(10, false)
	s.setRelayRates(1000, 0)
	quit := make(chan struct{})
	ca, _, done := splicedOn(t, s, quit)
	ca.Write(bytes.Repeat([]byte{'x'}, 3000)) // 1000 at once, then a wait of a second or more
	time.Sleep(100 * time.Millisecond)
	close(quit)
	select {
	case <-done:
	case <-time.After(700 * time.Millisecond):
		t.Fatal("the splice kept waiting after it was cut")
	}
}

// A splice ends at once when one leg ends while the other direction waits on a cap, and gives that direction's
// reservation back to the total bucket.
func TestSpliceRelayRateEndRefunds(t *testing.T) {
	s := NewServer(10, false)
	s.setRelayRates(1000, 1000)
	ca, cb, done := splicedOn(t, s, nil)
	ca.Write(bytes.Repeat([]byte{'x'}, 3000)) // 1000 at once, then the next 1000 wait about a second
	cb.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(cb, make([]byte, 1000)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // the second chunk is now held by the caps
	cb.Close()                         // the other direction reads EOF and the stream ends
	select {
	case <-done:
	case <-time.After(600 * time.Millisecond):
		t.Fatal("the splice kept waiting on a cap after the stream ended")
	}
	s.relayTotal.mu.Lock()
	tokens := s.relayTotal.tokens
	s.relayTotal.mu.Unlock()
	if tokens < -300 { // without the refund about -800: 1000 taken for bytes never sent
		t.Fatalf("total bucket at %.0f after the stream ended; the unsent reservation was not given back", tokens)
	}
}

// Under a stream that saturates -relay-rate-total, datagrams still pass at up to half of it, and their bytes count
// against the total, so the stream slows to make room.
func TestRelayRateTotalFairShare(t *testing.T) {
	const total = 20000
	s := NewServer(10, false)
	s.setRelayRates(0, total)
	ca, cb, _ := splicedOn(t, s, nil)
	stop := make(chan struct{})
	var streamed atomic.Int64
	go func() { // the stream: always more to send than the cap allows
		chunk := bytes.Repeat([]byte{'x'}, 4096)
		for {
			select {
			case <-stop:
				return
			default:
			}
			ca.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			ca.Write(chunk)
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := cb.Read(buf)
			streamed.Add(int64(n))
			if err != nil {
				return
			}
		}
	}()
	time.Sleep(300 * time.Millisecond) // the stream has spent the burst and holds the total at or below zero
	start, before := time.Now(), streamed.Load()
	var passed int
	for time.Since(start) < 2*time.Second { // 20000 B/s offered, the whole total
		if s.relayAllowDatagram(nil, 500) {
			passed += 500
		}
		time.Sleep(25 * time.Millisecond)
	}
	el := time.Since(start).Seconds()
	got := float64(streamed.Load() - before)
	close(stop)
	// the share: a burst of 10000 and 10000 B/s, so up to 30000 in 2 s; well above the burst alone
	if passed < 20000 {
		t.Fatalf("datagrams passed %d bytes in %.1fs under a saturating stream, want at least 20000", passed, el)
	}
	if got < 0.25*total*el {
		t.Fatalf("the stream moved %.0f bytes in %.1fs while datagrams took their share, want about half the total", got, el)
	}
	if sum := got + float64(passed); sum > total*el+2*total { // the rate plus one burst of each kind, at most
		t.Fatalf("stream %.0f and datagrams %d together over %.1fs: more than the total allows", got, passed, el)
	}
}

// Relayed datagrams over a cap are dropped, not delayed, and counted; under the cap they pass.
func TestUDPRelayRate(t *testing.T) {
	for name, rates := range map[string][2]int{"per player": {100, 0}, "total": {0, 100}, "none": {0, 0}} {
		t.Run(name, func(t *testing.T) {
			s, addr := startRelay(t, true)
			s.setRelayRates(rates[0], rates[1])
			srv, _ := net.ResolveUDPAddr("udp", addr)
			a, b := join(t, addr, "alice"), join(t, addr, "bob")
			meet(t, a, b)
			ua, ub := udpSock(t), udpSock(t)
			probeFrom(t, ub, addr, b)
			payload := strings.Repeat("p", 60)
			ua.WriteTo(relayPkt(a, a.token, b.id, payload), srv)
			if got := recvWithin(ub, time.Second); got == nil {
				t.Fatal("the first datagram, under the cap, did not arrive")
			}
			ua.WriteTo(relayPkt(a, a.token, b.id, payload), srv) // 40 bytes left of 100: over
			got := recvWithin(ub, 300*time.Millisecond)
			st := s.snapshot()
			if rates == [2]int{0, 0} {
				if got == nil || st.UDPDrops.RelayRate != 0 || st.RelayDroppedBytes != 0 {
					t.Fatalf("no cap: second datagram %q, relay_rate drops %d, dropped bytes %d", got, st.UDPDrops.RelayRate, st.RelayDroppedBytes)
				}
				return
			}
			if got != nil {
				t.Fatalf("a datagram over the cap was relayed: %q", got)
			}
			if st.UDPDrops.RelayRate != 1 || st.RelayDroppedBytes != 60 || st.RelayBytes != 60 {
				t.Fatalf("relay_rate drops %d, dropped bytes %d, relay bytes %d; want 1, 60, 60",
					st.UDPDrops.RelayRate, st.RelayDroppedBytes, st.RelayBytes)
			}
		})
	}
}

// /api/stats shows the caps in force and the counters, by their JSON names.
func TestStatsRelayRate(t *testing.T) {
	s := NewServer(10, false)
	if s.relayRate != defaultRelayRate || s.relayRateTotal != 0 || s.relayTotal != nil {
		t.Fatalf("defaults: per stream %d, total %d", s.relayRate, s.relayRateTotal)
	}
	s.setRelayRates(5000, 70000)
	atomic.StoreUint64(&s.relayThrottled, 7)
	atomic.StoreUint64(&s.relayDropped, 9)
	s.udpDrops.relayRate.Add(2)
	b, err := json.Marshal(s.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Throttled uint64 `json:"relay_throttled_bytes"`
		Dropped   uint64 `json:"relay_dropped_bytes"`
		Limits    struct {
			Rate  *int `json:"relay_rate"`
			Total *int `json:"relay_rate_total"`
		} `json:"limits"`
		Drops struct {
			RelayRate uint64 `json:"relay_rate"`
		} `json:"udp_drops"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Throttled != 7 || got.Dropped != 9 || got.Drops.RelayRate != 2 || got.Limits.Rate == nil || *got.Limits.Rate != 5000 ||
		got.Limits.Total == nil || *got.Limits.Total != 70000 {
		t.Fatalf("stats: %s", b)
	}
}

// A negative cap stops the server at start, from the command line or the environment.
func TestRelayRateFlagsRefuseNegative(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the server in a subprocess")
	}
	for _, c := range []struct{ env, want string }{
		{"RE_PSN_TEST_ARGS=-relay-rate=-1", "-relay-rate must not be negative"},
		{"RE_PSN_TEST_ARGS=-relay-rate-total=-1", "-relay-rate-total must not be negative"},
		{"RE_PSN_RELAY_RATE=-5", "-relay-rate must not be negative"},
		{"RE_PSN_RELAY_RATE_TOTAL=lots", "RE_PSN_RELAY_RATE_TOTAL: not a number"},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMainProcess$")
		cmd.Env = append(cleanEnv(), "RE_PSN_TEST_MAIN=1", "RE_PSN_ADDR=127.0.0.1:0", c.env)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.want) {
			t.Fatalf("%s: want a refusal with %q, got %v:\n%s", c.env, c.want, err, out)
		}
	}
}
