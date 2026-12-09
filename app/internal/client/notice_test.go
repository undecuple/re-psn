package client

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func noticeBody(seconds uint32, text []byte) []byte {
	e := &encoder{}
	e.u32(seconds)
	e.blob(text)
	return e.b
}

func TestDecodeNotice(t *testing.T) {
	before := time.Now()
	p, err := decodePush(typeNotice, noticeBody(300, []byte("Server restarting in 5 minutes for an update")))
	if err != nil {
		t.Fatal(err)
	}
	n := p.(*Notice)
	if n.Text != "Server restarting in 5 minutes for an update" || n.Seconds != 300 || n.Arrived.Before(before) {
		t.Fatalf("notice %+v", n)
	}
	if got := n.StopsAt().Sub(n.Arrived); got != 300*time.Second {
		t.Fatalf("StopsAt is %v after arrival", got)
	}
	if (Notice{Text: "x"}).StopsAt() != (time.Time{}) {
		t.Fatal("a notice without seconds has a stop time")
	}
	if _, err := decodePush(typeNotice, []byte{0, 0, 0, 1, 0, 5, 'a'}); err == nil {
		t.Fatal("a cut text decoded")
	}
}

// A server that breaks its promise (control characters, bad UTF-8, too long) cannot put them on the page.
func TestCleanNotice(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                        "plain",
		"Neustart – 5 Minuten":         "Neustart – 5 Minuten",
		"line\nbreak\ttab":             "line�break�tab",
		"esc\x1b[31m":                  "esc�[31m",
		"bad \xff byte":                "bad � byte",
		"bidi ‮ override":              "bidi � override",
		strings.Repeat("é", 101):       strings.Repeat("é", 100),
		strings.Repeat("x", 300):       strings.Repeat("x", maxNotice),
		"x" + strings.Repeat("é", 100): "x" + strings.Repeat("é", 99),
	} {
		if got := cleanNotice([]byte(in)); got != want {
			t.Errorf("cleanNotice(%q) = %q, want %q", in, got, want)
		}
		if got := cleanNotice([]byte(in)); len(got) > maxNotice {
			t.Errorf("cleanNotice(%q) is %d bytes", in, len(got))
		}
	}
}

// writeSecret writes a 0600 file the server accepts as a token or ban file.
func writeSecret(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestConformanceNotice: against the real server, a client that asks with WantNotice gets a notice sent from the
// admin API, and a client that asks later gets it before the CAPS reply; one that does not ask gets nothing.
func TestConformanceNotice(t *testing.T) {
	dir := t.TempDir()
	const read, write = "rEad-0123456789-abcdefghijKLMNOP", "wRite-9876543210-zyxwvutsrqPONML"
	readFile, writeFile, banFile := writeSecret(t, dir, "read", read), writeSecret(t, dir, "write", write), writeSecret(t, dir, "bans", "")
	var adminAddr string
	addr := startServerFlags(t, func() []string {
		adminAddr = freePort(t)
		return []string{"-admin", adminAddr, "-admin-read-token-file", readFile, "-admin-write-token-file", writeFile, "-admin-ban-file", banFile}
	})
	ctx := testCtx(t)

	asked, _ := hello(t, addr, "alice", 0)
	caps, err := asked.Caps(ctx, WantNotice)
	if err != nil || caps.Bits&CapNotice == 0 || caps.Version == "" {
		t.Fatalf("caps %+v, %v", caps, err)
	}
	if CapNotice != 0x200 { // notice is CAPS bit 9 on the wire; bit 8 is compatibility keys
		t.Fatalf("CapNotice %#x, bits %#x", CapNotice, caps.Bits)
	}
	if _, ok := asked.LastNotice(); ok {
		t.Fatal("a notice before any was sent")
	}
	plain, _ := hello(t, addr, "bob", 0)

	const text = "Server restarting in 5 minutes for an update"
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+adminAddr+"/admin/v1/notice",
		strings.NewReader(`{"text":"`+text+`","seconds":300}`))
	req.Header.Set("Authorization", "Bearer "+write)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin notice: %s", resp.Status)
	}
	n := waitPush[*Notice](t, asked)
	if n.Text != text || n.Seconds != 300 {
		t.Fatalf("notice %+v", n)
	}
	if last, ok := asked.LastNotice(); !ok || last.Text != text {
		t.Fatalf("LastNotice %+v %v", last, ok)
	}

	late, _ := hello(t, addr, "carol", 0)
	if _, err := late.Caps(ctx, WantNotice); err != nil {
		t.Fatal(err)
	}
	if last, ok := late.LastNotice(); !ok || last.Text != text || last.Seconds == 0 || last.Seconds > 300 {
		t.Fatalf("late asker: %+v %v", last, ok)
	}

	if _, err := plain.Caps(ctx, 0); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-plain.Events():
		t.Fatalf("push to a client that did not ask: %+v", p)
	case <-time.After(200 * time.Millisecond):
	}
	if _, ok := plain.LastNotice(); ok {
		t.Fatal("a notice for a client that did not ask")
	}
}
