package main

// Relay bandwidth caps. -relay-rate bounds each direction of each relay stream, and the datagrams each player sends
// through the relay; -relay-rate-total bounds all of them together. Both are byte token buckets whose burst is one
// second's worth. A stream that goes over waits before its bytes are passed on, so TCP slows the sender; a datagram that
// goes over is dropped, so the UDP loop never waits.
//
// Streams and datagrams share the total fairly. Streams reserve: they take their bytes from the total bucket even when it
// goes below zero, then wait until it is back, so steady stream traffic keeps it at or below zero and a datagram that
// needed a positive balance would never pass. Datagrams therefore have a share of their own, half the total rate with a
// burst of half a second's worth, that streams never draw on. A datagram first tries that share; if it passes there its
// bytes are still charged to the total bucket (taken without a check, as a stream reservation is), so the streams wait for
// them. Only when the share is spent does a datagram need free bytes in the total bucket itself. So:
//   - every relayed byte, stream or datagram, is charged to the total bucket, and the long-run rate stays at the cap;
//   - while streams are saturating the total, datagrams still get up to half of it, and the streams the rest;
//   - with no streams, datagrams get the whole rate (the share first, then the free bytes the share's charges leave);
//   - with no datagrams, the streams get the whole rate.
// A datagram larger than half of -relay-rate-total never fits the share, so it passes only when the total has free bytes.

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// defaultRelayRate is the default for -relay-rate, in bytes per second: 1 MiB/s (8 Mbit/s) each way per stream, well
// above what a game's peer traffic needs, so only a stream used to move bulk data meets it.
const defaultRelayRate = 1 << 20

// byteBucket is a token bucket counted in bytes, refilled at rate per second up to one second's worth. A nil bucket is
// no limit.
type byteBucket struct {
	mu     sync.Mutex
	rate   float64
	tokens float64
	last   time.Time
}

// newByteBucket returns a full bucket for rate bytes per second, or nil (no limit) when rate is 0 or less.
func newByteBucket(rate int) *byteBucket {
	if rate <= 0 {
		return nil
	}
	return &byteBucket{rate: float64(rate), tokens: float64(rate), last: time.Now()}
}

// refill adds what has accrued since the last call. The caller holds b.mu.
func (b *byteBucket) refill(now time.Time) {
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens += el * b.rate
		if b.tokens > b.rate {
			b.tokens = b.rate
		}
		b.last = now
	}
}

// reserve takes n bytes and returns how long to wait before sending them. The balance may go below zero, so a later
// caller waits behind this one: the long-run rate stays at the cap however many share the bucket.
func (b *byteBucket) reserve(n int, now time.Time) time.Duration {
	if b == nil || n <= 0 {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill(now)
	b.tokens -= float64(n)
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

// allow takes n bytes if the bucket holds that many now, and reports whether it did. A request larger than one
// second's worth is never allowed.
func (b *byteBucket) allow(n int, now time.Time) bool {
	if b == nil || n <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill(now)
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}

// refund gives back n bytes taken by allow or reserve and never sent: when a second bucket refused the same datagram, or
// a stream ended while it waited.
func (b *byteBucket) refund(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.mu.Lock()
	b.tokens += float64(n)
	if b.tokens > b.rate {
		b.tokens = b.rate
	}
	b.mu.Unlock()
}

// checkRelayRates refuses a negative -relay-rate or -relay-rate-total, as the other limits do.
func checkRelayRates(perStream, total int) error {
	if perStream < 0 {
		return errors.New("-relay-rate must not be negative")
	}
	if total < 0 {
		return errors.New("-relay-rate-total must not be negative")
	}
	return nil
}

// setRelayRates sets -relay-rate and -relay-rate-total (bytes per second, 0 for no limit). Call it before serving.
func (s *Server) setRelayRates(perStream, total int) {
	s.relayRate, s.relayRateTotal = perStream, total
	s.relayTotal = newByteBucket(total)
	s.relayDatagramShare = nil
	if total > 0 {
		s.relayDatagramShare = newByteBucket((total + 1) / 2) // half the total, never 0 (which would be no limit)
	}
}

// relayChunk is the most a stream reads at once: no more than one second's worth under either cap, so one read never
// takes more than a full bucket.
func (s *Server) relayChunk(max int) int {
	for _, r := range []int{s.relayRate, s.relayRateTotal} {
		if r > 0 && r < max {
			max = r
		}
	}
	return max
}

// relayWait holds n stream bytes until the caps let them through. It reports false if the stream was cut, the stream
// ended (ended is closed when either leg of the splice stops), or the server stopped while waiting; the reservation is
// then given back to dir and the total bucket, since those bytes are never sent. Bytes that had to wait are counted in
// relayThrottled.
func (s *Server) relayWait(dir *byteBucket, n int, quit, ended <-chan struct{}) bool {
	now := time.Now()
	d := dir.reserve(n, now)
	if t := s.relayTotal.reserve(n, now); t > d {
		d = t
	}
	if d <= 0 {
		return true
	}
	atomic.AddUint64(&s.relayThrottled, uint64(n))
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-quit:
	case <-ended:
	case <-s.stopped:
	}
	dir.refund(n)
	s.relayTotal.refund(n)
	return false
}

// relayAllowDatagram reports whether n payload bytes sent by a player (with its bucket, nil for none) fit under the caps
// now. A datagram that does not fit is counted and dropped by the caller. Under -relay-rate-total it passes on the
// datagram share, charged to the total, or else on free bytes in the total (see the top of this file).
func (s *Server) relayAllowDatagram(player *byteBucket, n int) bool {
	now := time.Now()
	if !player.allow(n, now) {
		return false
	}
	if s.relayTotal == nil {
		return true
	}
	if s.relayDatagramShare.allow(n, now) {
		s.relayTotal.reserve(n, now) // charged without a check: streams wait for these bytes
		return true
	}
	if !s.relayTotal.allow(n, now) {
		player.refund(n)
		return false
	}
	return true
}
