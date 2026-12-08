package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const restartText = "Server restarting in 5 minutes for an update"

// askNotices sends GET_CAPS with the want field and returns the CAPS bits. A NOTICE sent before the reply is left in
// c.pushes.
func askNotices(t *testing.T, c *tc, want uint32) uint32 {
	t.Helper()
	w := &writer{}
	w.u32(want)
	rt, r := c.call(msgGetCaps, w.b)
	if rt != msgCaps {
		t.Fatalf("GET_CAPS: reply 0x%02X", rt)
	}
	return r.u32()
}

// readNotice decodes a NOTICE payload and checks that nothing follows the text.
func readNotice(t *testing.T, r *reader) (uint32, string) {
	t.Helper()
	seconds, text := r.u32(), r.blob()
	if r.err != nil || len(r.b) != 0 {
		t.Fatalf("NOTICE body: err %v, %d bytes left", r.err, len(r.b))
	}
	return seconds, string(text)
}

// noPush checks, with a round trip that cannot itself bring a notice, that nothing was pushed to c.
func noPush(t *testing.T, c *tc) {
	t.Helper()
	w := &writer{}
	w.u16(0)
	w.u16(1)
	if rt, _ := c.call(msgSearchRooms, w.b); rt != msgRoomList {
		t.Fatalf("SEARCH_ROOMS: reply 0x%02X", rt)
	}
	if len(c.pushes) != 0 {
		t.Fatalf("unexpected pushes: %+v", c.pushes)
	}
}

// Only a client that set the want bit gets a NOTICE; one that sends GET_CAPS without the field, or never sends it (every
// client from before NOTICE), gets nothing new.
func TestNoticeOnlyToClientsThatAsked(t *testing.T) {
	s, addr := startServer(t)
	asked := dial(t, addr, "NPWR00001_00", "alice", 0)
	plain := dial(t, addr, "NPWR00001_00", "bob", 0)
	old := dial(t, addr, "NPWR00001_00", "carol", 0)
	if bits := askNotices(t, asked, wantNotice); bits&capNotice == 0 {
		t.Fatalf("CAPS bits %#x: no notice bit", bits)
	}
	if bits, _ := getCaps(t, player{c: plain}); bits&capNotice == 0 {
		t.Fatalf("CAPS bits %#x: the notice bit should be offered to everyone", bits)
	}
	if len(asked.pushes) != 0 {
		t.Fatalf("a NOTICE with no notice current: %+v", asked.pushes)
	}
	n, err := s.sendNotice(restartText, 300, time.Now())
	if err != nil || n != 1 {
		t.Fatalf("sendNotice = %d, %v; want 1 player", n, err)
	}
	if seconds, text := readNotice(t, asked.next(msgNotice)); seconds != 300 || text != restartText {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}
	noPush(t, plain)
	noPush(t, old)
}

// A GET_CAPS with the bit clear turns notices off again; one without the field leaves the choice alone.
func TestNoticeWantBitCanBeCleared(t *testing.T) {
	s, addr := startServer(t)
	c := dial(t, addr, "NPWR00001_00", "alice", 0)
	askNotices(t, c, wantNotice)
	getCaps(t, player{c: c}) // no want field: still asked
	if n, _ := s.sendNotice("first", 0, time.Now()); n != 1 {
		t.Fatalf("sent to %d", n)
	}
	if _, text := readNotice(t, c.next(msgNotice)); text != "first" {
		t.Fatalf("text %q", text)
	}
	askNotices(t, c, 0)
	if n, _ := s.sendNotice("second", 0, time.Now()); n != 0 {
		t.Fatalf("sent to %d after the bit was cleared", n)
	}
	noPush(t, c)
}

// A player who asks while a notice is current gets it before the CAPS reply, with the seconds that are left; one who
// asks after it ran out gets nothing.
func TestNoticeRepeatedToLateAsker(t *testing.T) {
	s, addr := startServer(t)
	if _, err := s.sendNotice(restartText, 300, time.Now()); err != nil {
		t.Fatal(err)
	}
	late := dial(t, addr, "NPWR00001_00", "late", 0)
	askNotices(t, late, wantNotice)
	if len(late.pushes) != 1 || late.pushes[0].t != msgNotice {
		t.Fatalf("pushes before CAPS: %+v", late.pushes)
	}
	seconds, text := readNotice(t, late.next(msgNotice))
	if text != restartText || seconds == 0 || seconds > 300 {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}

	// No stop time: kept for noticeKeep, then dropped.
	if _, err := s.sendNotice("no time", 0, time.Now().Add(-noticeKeep+time.Minute)); err != nil {
		t.Fatal(err)
	}
	askNotices(t, late, wantNotice)
	if seconds, text := readNotice(t, late.next(msgNotice)); seconds != 0 || text != "no time" {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}
	s.sendNotice("old", 0, time.Now().Add(-noticeKeep))
	s.sendNotice("old with time", 5, time.Now().Add(-6*time.Second))
	other := dial(t, addr, "NPWR00001_00", "other", 0)
	askNotices(t, other, wantNotice)
	if len(other.pushes) != 0 {
		t.Fatalf("an expired notice was repeated: %+v", other.pushes)
	}
}

func TestNoticeBounds(t *testing.T) {
	for _, text := range []string{"a", strings.Repeat("x", maxNoticeText), "Neustart in 5 Minuten – Update", "再起動まで5分",
		strings.Repeat("é", maxNoticeText/2), " leading and trailing spaces "} {
		if err := checkNoticeText(text); err != nil {
			t.Errorf("%q refused: %v", text, err)
		}
	}
	for _, text := range []string{"", strings.Repeat("x", maxNoticeText+1), strings.Repeat("é", maxNoticeText/2) + "x",
		"line\nbreak", "cr\rhere", "tab\there", "nul\x00", "del\x7f", "esc\x1b[31m", "bad \xff utf-8", "bidi ‮ override",
		"no-break space", "zero​width", "line separator", "c1 \u0085"} {
		if err := checkNoticeText(text); err == nil {
			t.Errorf("%q accepted", text)
		}
	}
	s := NewServer(10, false)
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, seconds := range []int64{-1, maxNoticeSeconds + 1} {
		if _, err := s.sendNotice("ok", seconds, time.Now()); !errors.Is(err, errNoticeSeconds) {
			t.Errorf("seconds %d: %v", seconds, err)
		}
	}
	if _, err := s.sendNotice("bad\n", 10, time.Now()); !errors.Is(err, errNoticeText) {
		t.Errorf("control character: %v", err)
	}
	s.mu.Lock()
	kept := s.notice
	s.mu.Unlock()
	if kept != nil {
		t.Fatal("a refused notice was kept")
	}
	if _, err := s.sendNotice("ok", maxNoticeSeconds, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The largest notice fits its frame: 4 + 2 + 200 bytes.
	if p := noticePayload(strings.Repeat("x", maxNoticeText), maxNoticeSeconds); len(p) != 206 {
		t.Fatalf("payload %d bytes", len(p))
	}
}

// Under -require-pass connect a connection that has not signed in is sent no notice, even if it asked; the choice is
// kept, so AUTH sends it the kept notice and later notices reach it.
func TestNoticeWaitsForSignIn(t *testing.T) {
	p := newPassTool(t)
	s, addr := startConnectServer(t, p, false)
	if _, err := s.sendNotice(restartText, 300, time.Now()); err != nil {
		t.Fatal(err)
	}
	c := dialRaw(t, addr)
	helloAck(t, c, "alice")
	if bits := askNotices(t, c, wantNotice); bits&capNotice != 0 {
		t.Fatalf("CAPS before sign-in shows %#x", bits)
	}
	if n, _ := s.sendNotice(restartText, 300, time.Now()); n != 0 || len(c.pushes) != 0 {
		t.Fatalf("a connection that has not signed in was sent a notice (%d, %+v)", n, c.pushes)
	}
	if rt, _ := c.auth(p.pass(connectClaims(time.Now(), "github:1"))); rt != msgOK {
		t.Fatalf("AUTH: 0x%02X", rt)
	}
	// The want sent before AUTH is kept: the kept notice arrives immediately before the OK.
	if len(c.pushes) != 1 {
		t.Fatalf("%d pushes before the AUTH OK, want the kept notice", len(c.pushes))
	}
	if seconds, text := readNotice(t, c.next(msgNotice)); text != restartText || seconds == 0 || seconds > 300 {
		t.Fatalf("kept NOTICE %d %q", seconds, text)
	}
	if n, _ := s.sendNotice("after", 0, time.Now()); n != 1 {
		t.Fatalf("sent to %d after sign-in", n)
	}
	if _, text := readNotice(t, c.next(msgNotice)); text != "after" {
		t.Fatalf("text %q", text)
	}
}

// stopNotice reaches the players who asked before Shutdown closes them; the rest are closed with no notice.
func TestStopNoticeBeforeShutdown(t *testing.T) {
	s, addr := startServer(t)
	asked := dial(t, addr, "NPWR00001_00", "alice", 0)
	plain := dial(t, addr, "NPWR00001_00", "bob", 0)
	askNotices(t, asked, wantNotice)
	getCaps(t, player{c: plain})
	start := time.Now()
	s.stopNotice(stopNoticeWait)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > stopNoticeWait {
		t.Fatalf("stop took %v", d)
	}
	if seconds, text := readNotice(t, asked.next(msgNotice)); seconds != 0 || text != stopNoticeText {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}
	for _, c := range []*tc{asked, plain} {
		c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if typ, _, err := readPacket(c.conn); err == nil {
			t.Fatalf("frame 0x%02X after the stop notice, want the connection closed", typ)
		}
	}
}

// stopNotice does not wait when nobody asked, and gives up on a player who does not read within the wait.
func TestStopNoticeIsBounded(t *testing.T) {
	s, addr := startServer(t)
	start := time.Now()
	s.stopNotice(stopNoticeWait)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("stop notice with no players took %v", d)
	}
	c := dial(t, addr, "NPWR00001_00", "alice", 0)
	askNotices(t, c, wantNotice)
	s.mu.Lock()
	var cl *client
	for _, x := range s.clients {
		cl = x
	}
	s.mu.Unlock()
	cl.output.mu.Lock()
	cl.output.retained++ // a frame that never finishes writing
	cl.output.mu.Unlock()
	start = time.Now()
	s.stopNotice(200 * time.Millisecond)
	if d := time.Since(start); d < 200*time.Millisecond || d > time.Second {
		t.Fatalf("stop notice waited %v, want about 200ms", d)
	}
	cl.output.mu.Lock()
	cl.output.retained--
	cl.output.mu.Unlock()
}

// The log gives the length of a notice, never its text: an operator's words do not go into the log, and a text cannot
// forge a log line.
func TestNoticeTextNeverLogged(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			buf := &syncBuf{}
			s, addr := startTCPUDPWith(t, func(s *Server) { s.log = newLogger(buf, slog.LevelDebug, format) })
			c := dial(t, addr, "NPWR00001_00", "alice", 0)
			askNotices(t, c, wantNotice)
			const marker = "Marker-7Q2v msg=forged level=ERROR"
			if _, err := s.sendNotice(marker, 60, time.Now()); err != nil {
				t.Fatal(err)
			}
			c.next(msgNotice)
			s.stopNotice(time.Second)
			out := buf.String()
			if !strings.Contains(out, "notice sent") || !strings.Contains(out, "stop notice sent") {
				t.Fatalf("log is missing the notice lines:\n%s", out)
			}
			if strings.Contains(out, "Marker-7Q2v") || strings.Contains(out, "forged") || strings.Contains(out, stopNoticeText) {
				t.Fatalf("notice text in the log:\n%s", out)
			}
			if !strings.Contains(out, "bytes") {
				t.Fatalf("log has no text length:\n%s", out)
			}
		})
	}
}

func TestAdminNotice(t *testing.T) {
	a, token := startModeration(t, moderationFile(t, ""))
	addr := startModeratedGame(t, a)
	c := dial(t, addr, "NPWR00001_00", "alice", 0)
	askNotices(t, c, wantNotice)

	body := `{"text":"` + restartText + `","seconds":300}`
	got := moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", token, body, http.StatusOK)
	if strings.TrimSpace(got) != `{"schema":1,"sent":1}` {
		t.Fatalf("answer %q", got)
	}
	if seconds, text := readNotice(t, c.next(msgNotice)); seconds != 300 || text != restartText {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}
	moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", token, `{"text":"no time"}`, http.StatusOK)
	if seconds, _ := readNotice(t, c.next(msgNotice)); seconds != 0 {
		t.Fatalf("seconds %d without a stop time", seconds)
	}

	// The read token is not enough, and nothing is sent when a request is refused.
	moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", testAdminToken, body, http.StatusForbidden)
	moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", "", body, http.StatusUnauthorized)
	moderationRequest(t, a, http.MethodGet, "/admin/v1/notice", token, "", http.StatusMethodNotAllowed)
	for _, bad := range []string{`{"text":""}`, `{"text":"a\nb"}`, `{"text":"` + strings.Repeat("x", 201) + `"}`,
		`{"text":"ok","seconds":-1}`, `{"text":"ok","seconds":86401}`, `{"text":"ok","extra":1}`, `{"text":"ok"} {}`, `not json`,
		`{"text":"ok","seconds":1.5}`} {
		moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", token, bad, http.StatusBadRequest)
	}
	noPush(t, c)
}

// Without the write token there is no notice endpoint: the read token gets the same refusal as any other write.
func TestAdminNoticeNeedsActions(t *testing.T) {
	a, _, _, _ := startAdmin(t, nil)
	r := moderationRequest(t, a, http.MethodPost, "/admin/v1/notice", testAdminToken, `{"text":"hi"}`, http.StatusForbidden)
	if !strings.Contains(r, "forbidden") {
		t.Fatalf("answer %q", r)
	}
}

// A clean stop of the real program (SIGTERM) sends the stop notice before the connection closes.
func TestStopSignalSendsNotice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM")
	}
	addr := freeAddr(t)
	srv := spawn(t, "server", t.TempDir(), nil, "-addr", addr, "-http=")
	var conn net.Conn
	waitFor(t, "the server", func() bool {
		var err error
		conn, err = net.Dial("tcp", addr)
		return err == nil
	})
	c := helloConn(t, conn, "NPWR00001_00", "alice", 0)
	askNotices(t, c, wantNotice)
	srv.cmd.Process.Signal(syscall.SIGTERM)
	if seconds, text := readNotice(t, c.next(msgNotice)); seconds != 0 || text != stopNoticeText {
		t.Fatalf("NOTICE %d %q", seconds, text)
	}
	if code := srv.wait(); code != 0 || !strings.Contains(srv.out.String(), "stop notice sent") {
		t.Fatalf("exit %d\n%s", code, srv.out.String())
	}
}
