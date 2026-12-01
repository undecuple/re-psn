package main

import (
	"net"
	"testing"
	"time"

	"github.com/sp00nznet/psnr/server/store"
)

// scoreIdentity is what a score request uses for the player's title and name. After a takeover has cleared the connection's
// commID it must refuse, so a score is never recorded under an empty title.
func TestScoreIdentityRefusesAfterTakeover(t *testing.T) {
	s, addr := startServer(t)
	a := dial(t, addr, "NPWR00001_00", "alice", 3658)
	var old *client
	s.mu.Lock()
	for _, c := range s.clients {
		if c.onlineID == "alice" {
			old = c
		}
	}
	s.mu.Unlock()
	if old == nil {
		t.Fatal("alice is not listed")
	}
	if who, ok := s.scoreIdentity(old); !ok || who.commID != "NPWR00001_00" || who.onlineID != "alice" {
		t.Fatalf("before the takeover: %+v %v", who, ok)
	}
	b, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	helloConn(t, b, "NPWR00001_00", "alice", 3658)
	if who, ok := s.scoreIdentity(old); ok {
		t.Fatalf("after the takeover the old connection still has an identity: %+v", who)
	}
	_ = a
}

// The old connection keeps sending scores while its name is taken over, again and again. Run with -race. Nothing may land under
// an empty title. The window is a few instructions wide, so this guards the behaviour and is not a proof.
func TestScoresNeverRecordedUnderEmptyTitle(t *testing.T) {
	s, addr := startServer(t)
	for i := 0; i < 300; i++ {
		a := dial(t, addr, "NPWR00001_00", "alice", 3658)
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				default:
				}
				w := &writer{}
				w.u32(1)
				w.u32(7)
				w.u8(0)
				w.u64(5)
				w.blob(nil)
				writePacket(a.conn, msgRecordScore, w.b)
				time.Sleep(20 * time.Microsecond)
			}
		}()
		time.Sleep(time.Millisecond)
		b, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		helloConn(t, b, "NPWR00001_00", "alice", 3658)
		close(stop)
		<-done
		b.Close()
	}
	ctx, cancel := storeCtx()
	defer cancel()
	if total, _, err := s.scores.Range(ctx, store.Key{Title: "", Board: 7}, 0, 10); err != nil || total != 0 {
		t.Fatalf("scores under an empty title: total %d err %v", total, err)
	}
}
