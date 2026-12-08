package tui

import (
	"context"
	"encoding/json"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const validPartnerFeed = `{"version":"0.10.0","clients":3,"rooms":[{"id":18446744073709551615,"title":"NPWR00001_00","label":"Game","max":2,"members":["alice","bob"],"age":"12s"}]}`

func TestPartnerFeedSendsNoIdentity(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/status/api/rooms" || r.ContentLength != 0 {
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

func TestPartnerFeedFallsBackOnNotFound(t *testing.T) {
	for _, suffix := range []string{"/status/", "/status/api/stats", "/status/api/rooms/"} {
		t.Run(suffix, func(t *testing.T) {
			var requests atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := requests.Add(1)
				if r.Method != http.MethodGet || r.ContentLength != 0 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Cookie")) != 0 {
					t.Errorf("unexpected method, body or credentials on request %d", call)
				}
				switch {
				case call == 1 && r.URL.RequestURI() == "/status/api/rooms":
					http.SetCookie(w, &http.Cookie{Name: "session", Value: "1", Path: "/"})
					http.NotFound(w, r)
				case call == 2 && r.URL.RequestURI() == "/status/api/stats":
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, strings.Replace(validPartnerFeed, `"version"`, `"boards":[],"version"`, 1))
				default:
					t.Errorf("request %d went to %s", call, r.URL.RequestURI())
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer s.Close()

			reader := partnerRoomsReader{now: time.Now}
			feed, err := reader.fetch(context.Background(), s.URL+suffix)
			if err != nil || feed.Clients != 3 || len(feed.Rooms) != 1 || feed.Rooms[0].ID != math.MaxUint64 {
				t.Fatalf("unexpected fallback result: %+v, %v", feed, err)
			}
			if got := requests.Load(); got != 2 {
				t.Fatalf("got %d requests, want 2", got)
			}
		})
	}
}

func TestPartnerRoomsEndpointsRejectInvalidURLs(t *testing.T) {
	for _, address := range []string{
		"ftp://192.0.2.1/status", "https:///status", "https://user@192.0.2.1/status",
		"https://192.0.2.1/status?", "https://192.0.2.1/status?view=rooms", "https://192.0.2.1/status#rooms",
	} {
		if rooms, stats, err := partnerRoomsEndpoints(address); rooms != "" || stats != "" || err != errPartnerStatus {
			t.Errorf("unexpected endpoints for %q: %q, %q, %v", address, rooms, stats, err)
		}
	}
}

func TestPartnerFeedRemembersNotFound(t *testing.T) {
	var rooms, stats, otherRooms atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status/api/rooms":
			if rooms.Add(1) == 1 {
				http.NotFound(w, r)
				return
			}
		case "/status/api/stats":
			stats.Add(1)
		case "/other/api/rooms":
			otherRooms.Add(1)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, validPartnerFeed)
	}))
	defer s.Close()

	now := time.Now()
	reader := partnerRoomsReader{now: func() time.Time { return now }}
	fetch := func(path string) {
		t.Helper()
		if _, err := reader.fetch(context.Background(), s.URL+path); err != nil {
			t.Fatal(err)
		}
	}
	fetch("/status")
	now = now.Add(10*time.Minute - time.Nanosecond)
	fetch("/status/api/stats")
	fetch("/other")
	if r, s, o := rooms.Load(), stats.Load(), otherRooms.Load(); r != 1 || s != 2 || o != 1 {
		t.Fatalf("before expiry got %d rooms, %d stats, %d other rooms requests", r, s, o)
	}
	now = now.Add(time.Nanosecond)
	fetch("/status")
	if r, s := rooms.Load(), stats.Load(); r != 2 || s != 2 {
		t.Fatalf("at expiry got %d rooms, %d stats requests", r, s)
	}
}

func TestPartnerRoomsEndpointsMapping(t *testing.T) {
	for address, want := range map[string]string{
		"http://192.0.2.1":                        "http://192.0.2.1",
		"http://192.0.2.1/":                       "http://192.0.2.1",
		"http://192.0.2.1/status":                 "http://192.0.2.1/status",
		"http://192.0.2.1/status/":                "http://192.0.2.1/status",
		"http://192.0.2.1/status/api/stats":       "http://192.0.2.1/status",
		"http://192.0.2.1/status/api/stats/":      "http://192.0.2.1/status",
		"http://192.0.2.1/status/api/rooms":       "http://192.0.2.1/status",
		"https://[2001:db8::1]:8080/api/rooms/":   "https://[2001:db8::1]:8080",
		"https://[2001:db8::1]:8080/api/stats":    "https://[2001:db8::1]:8080",
		"http://192.0.2.1/a%20b/api/stats":        "http://192.0.2.1/a%20b",
		"http://192.0.2.1/api/stats/api/rooms":    "http://192.0.2.1/api/stats",
		"http://192.0.2.1/status/api/statsextra/": "http://192.0.2.1/status/api/statsextra",
	} {
		rooms, stats, err := partnerRoomsEndpoints(address)
		if err != nil || rooms != want+"/api/rooms" || stats != want+"/api/stats" {
			t.Errorf("%q mapped to %q, %q, %v; want base %q", address, rooms, stats, err, want)
		}
	}
}

func TestPartnerFeedNoFallbackOnTransportError(t *testing.T) {
	var stats atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/stats" {
			stats.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, validPartnerFeed)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer s.Close()
	assertPartnerUnavailable(t, s.URL)
	if got := stats.Load(); got != 0 {
		t.Fatalf("got %d stats requests after a dropped connection, want 0", got)
	}
}

func TestPartnerFeedMemoryIsBounded(t *testing.T) {
	now := time.Now()
	reader := partnerRoomsReader{now: func() time.Time { return now }}
	for i := range 3 * maxPartnerFallbacks {
		reader.rememberNotFound(fmt.Sprintf("http://192.0.2.1/%d/api/rooms", i))
		now = now.Add(time.Second)
	}
	if got := len(reader.statsUntil); got != maxPartnerFallbacks {
		t.Fatalf("memory holds %d URLs, want %d", got, maxPartnerFallbacks)
	}
	// The most recent answers are kept, the oldest dropped.
	if !reader.useStats(fmt.Sprintf("http://192.0.2.1/%d/api/rooms", 3*maxPartnerFallbacks-1)) || reader.useStats("http://192.0.2.1/0/api/rooms") {
		t.Fatal("the bounded memory kept the wrong URLs")
	}
	now = now.Add(partnerFallbackTTL)
	if reader.useStats(fmt.Sprintf("http://192.0.2.1/%d/api/rooms", 3*maxPartnerFallbacks-1)) || len(reader.statsUntil) != 0 {
		t.Fatalf("expired entries kept: %d", len(reader.statsUntil))
	}
}

func TestPartnerFeedConcurrentFallback(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/rooms") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, validPartnerFeed)
	}))
	defer s.Close()
	reader := partnerRoomsReader{now: time.Now}
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := reader.fetch(context.Background(), fmt.Sprintf("%s/%d", s.URL, i%4)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := len(reader.statsUntil); got != 4 {
		t.Fatalf("memory holds %d URLs, want 4", got)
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
			// Names are cut to 64 bytes but nothing is deleted: the display rule shows the hidden characters as "?".
			Members: []string{strings.Repeat("x", 63), "a\u0080\u2067b"}, Age: strings.Repeat("x", 31),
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
	for _, tc := range []struct {
		name     string
		status   int
		fallback bool
	}{
		{"redirect", http.StatusFound, false},
		{"unauthorized", http.StatusUnauthorized, false},
		{"server error", http.StatusInternalServerError, false},
		{"fallback redirect", http.StatusFound, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rooms, stats atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/rooms":
					rooms.Add(1)
					if tc.fallback {
						http.NotFound(w, r)
						return
					}
				case "/api/stats":
					stats.Add(1)
				default:
					t.Errorf("unexpected request to %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", target.URL)
				w.WriteHeader(tc.status)
				io.WriteString(w, validPartnerFeed)
			}))
			defer s.Close()
			assertPartnerUnavailable(t, s.URL)
			var wantStats int32
			if tc.fallback {
				wantStats = 1
			}
			if r, s := rooms.Load(), stats.Load(); r != 1 || s != wantStats {
				t.Fatalf("got %d rooms, %d stats requests; want 1 rooms, %d stats", r, s, wantStats)
			}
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
				if r.URL.Path != "/api/rooms" {
					t.Errorf("unexpected request to %s", r.URL.Path)
				}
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
		if r.URL.Path != "/api/rooms" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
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

func TestPartnerFeedFallbackSharesTimeout(t *testing.T) {
	var stats atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/rooms":
			time.Sleep(1250 * time.Millisecond)
			http.NotFound(w, r)
		case "/api/stats":
			stats.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			// The body arrives within a fresh three seconds, but after the shared deadline.
			select {
			case <-r.Context().Done():
			case <-time.After(2500 * time.Millisecond):
				io.WriteString(w, validPartnerFeed)
			}
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer s.Close()

	start := time.Now()
	assertPartnerUnavailable(t, s.URL)
	if elapsed := time.Since(start); elapsed < 2750*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("slow fallback took %v, want about 3s", elapsed)
	}
	if got := stats.Load(); got != 1 {
		t.Fatalf("got %d stats requests, want 1", got)
	}
}

func TestPartnerStatusImports(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "partner_status.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"net/http": true, "net/url": true, "encoding/json": true, "context": true, "io": true,
		"time": true, "strings": true, "sync": true, "unicode": true, "errors": true, "mime": true,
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
		if r.URL.Path != "/api/rooms" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func assertPartnerUnavailable(t *testing.T, url string) {
	t.Helper()
	reader := partnerRoomsReader{now: time.Now}
	got, err := reader.fetch(context.Background(), url)
	if err != errPartnerStatus || err.Error() != "Not available" || !reflect.DeepEqual(got, PartnerFeed{}) {
		t.Fatalf("got %+v, %v; want an empty feed and Not available", got, err)
	}
}

// A watched server's members keep their names, with its display tags (only valid ones) and signed-in marks beside them,
// lined up with the names kept; app.js shows them. A server before display tags gives neither.
func TestPartnerFeedShowsDisplayTags(t *testing.T) {
	feed, err := decodePartnerRooms([]byte(`{"version":"0.14.0","clients":3,"rooms":[{"id":1,"title":"T","label":"Game","max":4,` +
		`"members":["Ratchet ✓, x","Clank","Qwark"],"tags":["a3f9","","<b>","beef"],"signed_in":[false,true],"age":"1s"},` +
		`{"id":2,"title":"T","label":"Game","max":4,"members":["Old"],"age":"1s"}]}`))
	if err != nil || len(feed.Rooms) != 2 {
		t.Fatalf("%+v %v", feed, err)
	}
	r := feed.Rooms[0]
	if strings.Join(r.Members, "|") != "Ratchet ✓, x|Clank|Qwark" || strings.Join(r.Tags, "|") != "a3f9||" || fmt.Sprint(r.SignedIn) != "[false true false]" {
		t.Fatalf("room %+v", r)
	}
	if got := DisplayName(r.Members[0]); got != "Ratchet????x" {
		t.Fatalf("display %q", got)
	}
	if old := feed.Rooms[1]; old.Tags != nil || old.SignedIn != nil {
		t.Fatalf("a server before tags: %+v", old)
	}
	// Every hostile name from a watched server is kept whole, nothing deleted, and shows by the display rule.
	var names []string
	for _, c := range nameAttacks {
		b, _ := json.Marshal(c.name)
		names = append(names, string(b))
	}
	feed, err = decodePartnerRooms([]byte(`{"version":"1","clients":1,"rooms":[{"id":1,"title":"T","label":"G","max":32,"members":[` +
		strings.Join(names[:16], ",") + `],"age":"1s"}]}`))
	if err != nil || len(feed.Rooms) != 1 || len(feed.Rooms[0].Members) != 16 {
		t.Fatalf("%+v %v", feed, err)
	}
	for i, name := range feed.Rooms[0].Members {
		// JSON turns invalid UTF-8 into U+FFFD, one per byte, which shows as one "?" each, as the byte would.
		if got := DisplayName(name); got != nameAttacks[i].shown {
			t.Errorf("watched name %q shows %q, want %q", nameAttacks[i].name, got, nameAttacks[i].shown)
		}
	}
}
