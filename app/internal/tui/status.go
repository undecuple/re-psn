package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/undecuple/re-psn/app/internal/client"
)

// Query is what one refresh of the Status screen asks the server.
type Query struct {
	StatusURL       string // optional HTTP status page base URL
	StatusTokenFile string // optional local Bearer token file
	Server          string // host:port
	Title           string // the title's communication ID; empty means only HELLO
	Board           uint32
	Boards          bool // read Board's ranking too
}

// Snapshot is what the server answered.
type Snapshot struct {
	HTTP            *HTTPStats // nil means the game-protocol snapshot
	HTTPUnavailable bool       // configured HTTP failed; protocol fallback was attempted
	Ack             client.HelloAck
	Name            string        // the throwaway online ID the app said HELLO with
	RTT             time.Duration // the HELLO round trip
	Rooms           client.RoomList
	Ranking         client.Ranking
	RankErr         error          // reading the board failed; the rooms are still good
	Notice          *client.Notice // the server's current notice, if it has one (a restart warning); nil for none
}

// Fetcher reads a Snapshot. NativeStatus uses configured HTTP or the game protocol; tests use a fake.
type Fetcher interface {
	Fetch(ctx context.Context, q Query) (Snapshot, error)
}

// probeTitle is the communication ID used when no title is set: no real title has it, so it sees no game's rooms.
const probeTitle = "RE-PSN-CHECK"

// capsWait bounds the GET_CAPS a check sends to ask for notices, so a server that never answers it costs little.
const capsWait = 500 * time.Millisecond

// MaxRooms and MaxRows bound one refresh.
const (
	MaxRooms = 50
	MaxRows  = 20
)

// Protocol is the Fetcher that connects to the server, says HELLO under a throwaway name and asks with
// SEARCH_ROOMS and GET_RANKING. It never uses the HTTP status page.
type Protocol struct{}

// Fetch opens one connection per call and closes it before it returns.
func (Protocol) Fetch(ctx context.Context, q Query) (Snapshot, error) {
	var s Snapshot
	c, err := client.Dial(ctx, q.Server)
	if err != nil {
		return s, err
	}
	defer c.Close()
	if s.Name, err = throwawayName(); err != nil {
		return s, err
	}
	title := q.Title
	if title == "" {
		title = probeTitle
	}
	start := time.Now()
	if s.Ack, err = c.Hello(ctx, client.Hello{CommID: title, OnlineID: s.Name}); err != nil {
		return s, err
	}
	s.RTT = time.Since(start)
	// Ask for notices, so a current one (such as a restart warning) is sent before the reply. An older server answers
	// ERROR 1 or ignores the want field, and one that does not answer at all gets capsWait; either way the check goes on.
	capsCtx, cancel := context.WithTimeout(ctx, capsWait)
	_, err = c.Caps(capsCtx, client.WantNotice)
	cancel()
	if err == nil {
		if n, ok := c.LastNotice(); ok {
			s.Notice = &n
		}
	} else if ctx.Err() != nil {
		return s, err
	}
	if q.Title == "" {
		return s, nil
	}
	if s.Rooms, err = c.SearchRooms(ctx, 0, MaxRooms); err != nil {
		return s, err
	}
	if q.Boards {
		s.Ranking, s.RankErr = c.Ranking(ctx, q.Board, 1, MaxRows)
	}
	return s, nil
}

// throwawayName is "view-" and 10 random hex digits (15 bytes), so it never takes the player's own name.
func throwawayName() (string, error) {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random name: %w", err)
	}
	return "view-" + hex.EncodeToString(b[:]), nil
}
