package main

// NOTICE is a short text from the operator to every player whose client asked for it, such as a warning before a
// restart. A client asks with the optional want field of GET_CAPS (caps.go); a client that never sets it, which is
// every client from before NOTICE, is never sent one:
//
//	GET_CAPS  req u32 | want u32 (optional; bit 0: send me NOTICE pushes)
//	NOTICE    seconds u32 | text blob   (push 0xA9; seconds 0: no stop time given)
//
// The text is 1 to 200 bytes of UTF-8 with printable characters only. The server keeps the latest notice until its
// stop time, or for noticeKeep when it has none, and sends it again, with the seconds left, to a player who asks
// later. The text is never logged, only its length.

import (
	"errors"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	msgNotice = 0xA9 // push: seconds u32 | text blob

	wantNotice = 1 << 0 // GET_CAPS want bit: send this connection NOTICE pushes

	maxNoticeText    = 200   // bytes of text
	maxNoticeSeconds = 86400 // a stop time at most a day ahead

	noticeKeep     = 10 * time.Minute // how long a notice without a stop time is repeated to players who ask
	stopNoticeText = "Server stopping"
	stopNoticeWait = 2 * time.Second // the most a clean stop waits for the stop notice to be written
)

// notice is the latest notice, kept under s.mu.
type notice struct {
	text   string
	stopAt time.Time // zero: no stop time given
	until  time.Time // repeated to players who ask before this
}

var (
	errNoticeText    = errors.New("text must be 1 to 200 bytes of UTF-8 with printable characters only")
	errNoticeSeconds = errors.New("seconds must be from 0 to 86400")
)

// checkNoticeText accepts 1 to maxNoticeText bytes of valid UTF-8 in which every character is printable as Go defines
// it: letters, marks, numbers, punctuation, symbols and the ASCII space. Control and format characters (line breaks,
// tabs, direction overrides) and other spaces are refused, so a notice cannot change how a log line or a screen reads.
func checkNoticeText(text string) error {
	if text == "" || len(text) > maxNoticeText || !utf8.ValidString(text) {
		return errNoticeText
	}
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return errNoticeText
		}
	}
	return nil
}

func noticePayload(text string, seconds uint32) []byte {
	w := &writer{}
	w.u32(seconds)
	w.blob([]byte(text))
	return w.b
}

// current is the payload of n as it stands at now, or nil when there is none or it has run out.
func (n *notice) current(now time.Time) []byte {
	if n == nil || !now.Before(n.until) {
		return nil
	}
	var seconds uint32
	if !n.stopAt.IsZero() {
		seconds = uint32((n.stopAt.Sub(now) + time.Second - 1) / time.Second) // rounded up, so never 0 before the stop
	}
	return noticePayload(n.text, seconds)
}

// sendNotice keeps text as the latest notice and sends it to every player who asked for notices. seconds is how long
// until the server expects to stop, 0 for none. It returns the number of players it was sent to.
func (s *Server) sendNotice(text string, seconds int64, now time.Time) (int, error) {
	if err := checkNoticeText(text); err != nil {
		return 0, err
	}
	if seconds < 0 || seconds > maxNoticeSeconds {
		return 0, errNoticeSeconds
	}
	n := &notice{text: text, until: now.Add(noticeKeep)}
	if seconds > 0 {
		n.stopAt = now.Add(time.Duration(seconds) * time.Second)
		n.until = n.stopAt
	}
	s.mu.Lock()
	s.notice = n
	sent := s.broadcastNotice(noticePayload(text, uint32(seconds)))
	s.mu.Unlock()
	s.log.Info("notice sent", "bytes", len(text), "seconds", seconds, "players", len(sent))
	return len(sent), nil
}

// broadcastNotice queues p to every registered player who asked for notices and returns them. The caller holds s.mu.
func (s *Server) broadcastNotice(p []byte) []*client {
	var sent []*client
	for _, c := range s.clients {
		if c.wantNotice && c.commID != "" && !c.outputClosed() {
			c.send(msgNotice, p)
			sent = append(sent, c)
		}
	}
	return sent
}

// stopNotice tells every player who asked for notices that the server is stopping, then waits until those frames are
// written, the connections are gone, or wait has passed. It is best effort: Shutdown closes the connections after it.
func (s *Server) stopNotice(wait time.Duration) {
	s.mu.Lock()
	s.notice = &notice{text: stopNoticeText, until: time.Now().Add(wait)} // a player who asks while this waits hears it too
	sent := s.broadcastNotice(noticePayload(stopNoticeText, 0))
	s.mu.Unlock()
	s.log.Info("stop notice sent", "players", len(sent))
	deadline := time.Now().Add(wait)
	for _, c := range sent {
		for !c.outputIdle() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
}
