package tui

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const validPartnerFeed = `{"version":"0.10.0","clients":3,"rooms":[{"id":18446744073709551615,"title":"NPWR00001_00","label":"Game","max":2,"members":["alice","bob"],"age":"12s"}]}`

func TestPartnerFeedSendsNoIdentity(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/status/api/stats" || r.ContentLength != 0 {
			t.Errorf("unexpected request: %s %s, content length %d", r.Method, r.URL.RequestURI(), r.ContentLength)
		}
		for _, name := range []string{"Authorization", "Cookie"} {
			if len(r.Header.Values(name)) != 0 {
				t.Errorf("request included %s", name)
			}
		}
		if r.UserAgent() != "re-psn-app" {
			t.Errorf("unexpected user agent: %q", r.UserAgent())
		}
		// A cookie set by one response must never be sent back on the next request.
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "1", Path: "/"})
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, validPartnerFeed)
	}))
	defer s.Close()
	if _, err := FetchPartnerRooms(context.Background(), s.URL+"/status/"); err != nil {
		t.Fatal(err)
	}
	got, err := FetchPartnerRooms(context.Background(), s.URL+"/status/")
	want := PartnerFeed{
		Version: "0.10.0",
		Clients: 3,
		Rooms: []PartnerRoom{{
			ID: math.MaxUint64, Title: "NPWR00001_00", Label: "Game", Max: 2, Current: 2,
			Members: []string{"alice", "bob"}, Age: "12s",
		}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestPartnerFeedIgnoresBoardsAndLimits(t *testing.T) {
	withExtras := strings.Replace(validPartnerFeed, `"version"`, `"boards":[{"leader":"ignored"}],"limits":"ignored","relay":{"ignored":true},"version"`, 1)
	withExtras = strings.Replace(withExtras, `"title"`, `"rtt_ms":"ignored","current":"ignored","title"`, 1)
	ctx := context.Background()
	want, err := FetchPartnerRooms(ctx, servePartnerBody(t, validPartnerFeed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := FetchPartnerRooms(ctx, servePartnerBody(t, withExtras))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("extra fields changed the result: %+v, %v", got, err)
	}
}

func TestPartnerFeedRowAndMemberCaps(t *testing.T) {
	makeRoom := func(id, max int) string {
		return fmt.Sprintf(`{"id":%d,"max":%d,"members":[%s"dropped"]}`, id, max, strings.Repeat(`"kept",`, 16))
	}
	rows := []string{makeRoom(1, 255), makeRoom(2, 2)}
	for id := 3; id <= 101; id++ {
		rows = append(rows, fmt.Sprintf(`{"id":%d,"max":1}`, id))
	}
	for _, count := range []int{100, 101} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			body := `{"rooms":[` + strings.Join(rows[:count], ",") + `]}`
			feed, err := FetchPartnerRooms(context.Background(), servePartnerBody(t, body))
			if err != nil || len(feed.Rooms) != 100 || feed.More != (count > 100) {
				t.Fatalf("got %d rooms, more %t, error %v", len(feed.Rooms), feed.More, err)
			}
			for i, room := range feed.Rooms {
				if room.ID != uint64(i+1) {
					t.Fatalf("room %d has ID %d", i, room.ID)
				}
			}
			for i, size := range []int{16, 2} {
				if members := feed.Rooms[i].Members; len(members) != size || strings.Join(members, "") != strings.Repeat("kept", size) {
					t.Errorf("room %d has unexpected members: %v", i+1, members)
				}
			}
			if feed.Rooms[0].Current != 17 || feed.Rooms[1].Current != 2 {
				t.Errorf("unexpected player counts: %d, %d", feed.Rooms[0].Current, feed.Rooms[1].Current)
			}
		})
	}
}

func TestPartnerFeedStripsAndCapsText(t *testing.T) {
	// The 3-byte rune would straddle the byte cap and must be dropped whole.
	text := func(limit int) string {
		return strings.Repeat("x", limit-1) + `\u202e\u0000` + "界tail"
	}
	body := fmt.Sprintf(`{"version":"%s","rooms":[{"title":"%s","label":"a\n\u061c\u200e\u200f\u202a\u202e\u2066\u2069\u001b\u007f\u0085b%s","max":2,"members":["%s","a\u0080\u2067b"],"age":"%s"}]}`,
		text(32), text(64), text(62), text(64), text(32))
	got, err := FetchPartnerRooms(context.Background(), servePartnerBody(t, body))
	want := PartnerFeed{
		Version: strings.Repeat("x", 31),
		Rooms: []PartnerRoom{{
			Title: strings.Repeat("x", 63), Label: "ab" + strings.Repeat("x", 61), Max: 2, Current: 2,
			Members: []string{strings.Repeat("x", 63), "ab"}, Age: strings.Repeat("x", 31),
		}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	if got := partnerText("A\u2028B\u2029C\u200bD\u200cE\u200dF\ufeffG\u00adH\U000e0001I\U000e007fJ", 64); got != "ABCDEFGHIJ" {
		t.Fatalf("invisible or layout characters were kept: %q", got)
	}
	if got := partnerText("é界 b", 64); got != "é界 b" {
		t.Fatalf("visible text was changed: %q", got)
	}
	if got := partnerText("a"+strings.Repeat("界", 21)+"b", 64); got != "a"+strings.Repeat("界", 21) {
		t.Fatalf("text ending at the exact byte limit was changed: %q", got)
	}
}

func TestPartnerFeedRefusesRedirectsAndHTTPErrors(t *testing.T) {
	var forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, validPartnerFeed)
	}))
	defer target.Close()
	for _, status := range []int{http.StatusFound, http.StatusUnauthorized, http.StatusInternalServerError} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", target.URL)
				w.WriteHeader(status)
				io.WriteString(w, validPartnerFeed)
			}))
			defer s.Close()
			assertPartnerUnavailable(t, s.URL)
		})
	}
	if forwarded.Load() != 0 {
		t.Fatal("redirect was followed")
	}
}

func TestPartnerFeedRefusesNonJSON(t *testing.T) {
	for _, contentType := range []string{"text/plain", "application/json; charset=", ""} {
		t.Run(contentType, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", contentType)
				io.WriteString(w, validPartnerFeed)
			}))
			defer s.Close()
			assertPartnerUnavailable(t, s.URL)
		})
	}
}

func TestPartnerFeedBodyCap(t *testing.T) {
	const limit = 256 << 10
	body := validPartnerFeed + strings.Repeat(" ", limit-len(validPartnerFeed))
	if _, err := FetchPartnerRooms(context.Background(), servePartnerBody(t, body)); err != nil {
		t.Fatalf("body at the byte limit was refused: %v", err)
	}
	assertPartnerUnavailable(t, servePartnerBody(t, body+" "))
}

func TestPartnerFeedRejectsMalformedData(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":     `{"rooms":[}`,
		"trailing JSON": `{"rooms":[]} {}`,
		"missing rooms": `{"clients":0}`,
		"null rooms":    `{"rooms":null}`,
		"wrong rooms":   `{"rooms":{}}`,
		"low clients":   `{"clients":-1,"rooms":[]}`,
		"high clients":  `{"clients":1000001,"rooms":[]}`,
		"low max":       `{"rooms":[{"max":0}]}`,
		"high max":      `{"rooms":[{"max":256}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			assertPartnerUnavailable(t, servePartnerBody(t, body))
		})
	}
	got, err := FetchPartnerRooms(context.Background(), servePartnerBody(t, `{"clients":1000000,"rooms":[]}`))
	if err != nil || got.Clients != 1_000_000 || len(got.Rooms) != 0 || got.More {
		t.Fatalf("valid empty rooms refused: %+v, %v", got, err)
	}
}

func TestPartnerFeedTimeout(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"rooms":[`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(6 * time.Second):
			io.WriteString(w, `]}`)
		}
	}))
	defer s.Close()
	start := time.Now()
	assertPartnerUnavailable(t, s.URL)
	if elapsed := time.Since(start); elapsed < 2750*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("slow body took %v, want about 3s", elapsed)
	}
}

func TestPartnerStatusImports(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "partner_status.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"net/http": true, "net/url": true, "encoding/json": true, "context": true, "io": true,
		"time": true, "strings": true, "unicode": true, "errors": true, "mime": true,
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !allowed[path] {
			t.Errorf("unexpected import: %s", spec.Path.Value)
		}
	}
}

func servePartnerBody(t *testing.T, body string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func assertPartnerUnavailable(t *testing.T, url string) {
	t.Helper()
	got, err := FetchPartnerRooms(context.Background(), url)
	if err != errPartnerStatus || err.Error() != "Not available" || !reflect.DeepEqual(got, PartnerFeed{}) {
		t.Fatalf("got %+v, %v; want an empty feed and Not available", got, err)
	}
}
