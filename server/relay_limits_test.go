package main

import (
	"context"
	"io"
	"net"
	"testing"
	"time"
)

// Both relay legs hold their connection slots until the raw stream closes,
// including the accepting leg after its handshake handler hands it off.
func TestRelayLegsHoldConnectionSlots(t *testing.T) {
	for _, perAddress := range []bool{false, true} {
		name := "total"
		if perAddress {
			name = "per-address"
		}
		t.Run(name, func(t *testing.T) {
			s := NewServer(10, false)
			s.relay = true
			s.maxConns, s.maxPerAddr = 4, 0
			if perAddress {
				s.maxConns, s.maxPerAddr = 0, 4
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := s.Shutdown(ctx); err != nil {
					t.Error(err)
				}
			})
			go s.Serve(ln)
			addr := ln.Addr().String()
			a, b := join(t, addr, "alice"), join(t, addr, "bob")
			meet(t, a, b)
			b.c.next(msgRoute)

			ac, err := net.Dial("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ac.Close() })
			w := &writer{}
			w.u32(1)
			w.u32(a.id)
			w.u32(a.token)
			w.u32(b.id)
			w.u16(3658)
			if err := writePacket(ac, msgStreamConnect, w.b); err != nil {
				t.Fatal(err)
			}
			offer := b.c.next(msgStreamOffer)
			w = &writer{}
			w.u32(b.id)
			w.u32(b.token)
			w.u32(offer.u32())
			bc, rt := streamLeg(t, addr, msgStreamAccept, w.b)
			if rt != msgStreamReady {
				t.Fatalf("accept: 0x%02X", rt)
			}
			ac.SetDeadline(time.Now().Add(2 * time.Second))
			if rt, _, err := readPacket(ac); err != nil || rt != msgStreamReady {
				t.Fatalf("connect: 0x%02X, %v", rt, err)
			}
			bc.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := ac.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			var buf [1]byte
			if _, err := io.ReadFull(bc, buf[:]); err != nil || buf[0] != 'x' {
				t.Fatalf("relay read: %q, %v", buf, err)
			}

			// A valid HELLO must be refused while the two players and two raw
			// legs occupy all four slots. Repeat to cover handler handoff.
			for i := 0; i < 5; i++ {
				conn, err := net.Dial("tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				conn.SetDeadline(time.Now().Add(time.Second))
				w = &writer{}
				w.u32(1)
				w.str("NPWR00001_00", 12)
				w.str("carol", 16)
				w.u16(3658)
				writePacket(conn, msgHello, w.b)
				rt, _, readErr := readPacket(conn)
				conn.Close()
				if readErr == nil {
					t.Fatalf("extra connection answered 0x%02X while both relay legs were open", rt)
				}
				if ne, ok := readErr.(net.Error); ok && ne.Timeout() {
					t.Fatalf("extra connection was left open: %v", readErr)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if n := connsOpen(s); n != 4 {
				t.Fatalf("%d connections counted, want both players and both relay legs", n)
			}
			ac.Close()
			ac.Close() // repeated close must release no additional slots
			deadline := time.Now().Add(2 * time.Second)
			for connsOpen(s) != 2 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if n := connsOpen(s); n != 2 {
				t.Fatalf("%d connections counted after relay close, want two players", n)
			}
			dial(t, addr, "NPWR00001_00", "carol", 3658)
		})
	}
}
