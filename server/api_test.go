package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func statusCode(s *Server, path, auth string) int {
	req := httptest.NewRequest("GET", path, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, req)
	return w.Code
}

func TestStatusToken(t *testing.T) {
	s := NewServer(10, false)
	if got := statusCode(s, "/api/stats", ""); got != http.StatusOK {
		t.Fatalf("no token configured: got %d, want 200", got)
	}
	s.httpToken = "sesame"
	for _, c := range []struct {
		path, auth string
		want       int
	}{
		{"/", "", 401},
		{"/api/stats", "", 401},
		{"/api/stats", "Bearer wrong", 401},
		{"/api/stats?token=wrong", "", 401},
		{"/api/stats", "Bearer sesame", 200},
		{"/api/stats?token=sesame", "", 200},
		{"/?token=sesame", "", 200},
	} {
		if got := statusCode(s, c.path, c.auth); got != c.want {
			t.Errorf("%s auth %q: got %d, want %d", c.path, c.auth, got, c.want)
		}
	}
}

func TestPublicRoomsAccess(t *testing.T) {
	s := NewServer(10, false)
	for _, c := range []struct {
		name          string
		enabled       bool
		token, path   string
		authorization string
		want          int
	}{
		{"off without token configured", false, "", "/api/rooms", "", http.StatusNotFound},
		{"off with token supplied", false, "sesame", "/api/rooms", "Bearer sesame", http.StatusNotFound},
		{"off requires token when configured", false, "sesame", "/api/rooms", "", http.StatusUnauthorized},
		{"on without token", true, "sesame", "/api/rooms", "", http.StatusOK},
		{"on with token", true, "sesame", "/api/rooms", "Bearer sesame", http.StatusOK},
		{"on with wrong token", true, "sesame", "/api/rooms", "Bearer wrong", http.StatusOK},
		{"stats stay protected", true, "sesame", "/api/stats", "", http.StatusUnauthorized},
		{"page stays protected", true, "sesame", "/", "", http.StatusUnauthorized},
		{"health stays protected", true, "sesame", "/healthz", "", http.StatusUnauthorized},
		{"other paths stay protected", true, "sesame", "/api/rooms/", "", http.StatusUnauthorized},
		{"longer name stays protected", true, "sesame", "/api/roomsX", "", http.StatusUnauthorized},
		{"dot segments stay protected", true, "sesame", "/api/rooms/../api/stats", "", http.StatusUnauthorized},
		{"double slash stays protected", true, "sesame", "//api/rooms", "", http.StatusUnauthorized},
		{"query on another path stays protected", true, "sesame", "/api/stats?x=/api/rooms", "", http.StatusUnauthorized},
		// %72 is "r": the decoded path is /api/rooms itself, so it is the public feed when on and protected when off
		{"escaped name is the same path when on", true, "sesame", "/api/%72ooms", "", http.StatusOK},
		{"escaped name stays protected when off", false, "sesame", "/api/%72ooms", "", http.StatusUnauthorized},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.publicRooms, s.httpToken = c.enabled, c.token
			if got := statusCode(s, c.path, c.authorization); got != c.want {
				t.Errorf("%s: got %d, want %d", c.path, got, c.want)
			}
		})
	}
}

func TestPublicRoomsMethods(t *testing.T) {
	s := NewServer(10, false)
	s.publicRooms = true
	s.httpToken = "sesame"
	h := s.HTTP()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/rooms", nil))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" ||
			w.Header().Get("Cache-Control") != "public, max-age=1" || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("%s: unexpected status or headers: %d %v", method, w.Code, w.Header())
		}
		if method == http.MethodHead && w.Body.Len() != 0 {
			t.Errorf("HEAD sent a body: %s", w.Body)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/rooms", nil))
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: got %d %v, want 405 and Allow: GET, HEAD", w.Code, w.Header())
	}
	// a shared cache must not keep a URL that carries the status token
	for _, target := range []string{"/api/rooms?token=sesame", "/api/rooms?token=wrong", "/api/rooms?token="} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: got %d %q, want 200 and no-store", target, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	// with the feed off, every method on /api/rooms still needs the token
	s.publicRooms = false
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/rooms", nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s while off: got %d, want 401", method, w.Code)
		}
	}
}

// The feed is encoded once per snapshot: every request inside one snapshot gets the same bytes, not a new encoding.
func TestPublicRoomsEncodedOnce(t *testing.T) {
	s := NewServer(10, false)
	s.publicRooms = true
	now := time.Unix(1000, 0)
	s.statsCache = &snapshotCache{ttl: time.Second, now: func() time.Time { return now }}
	a, b := s.statsView().roomsFeed, s.statsView().roomsFeed
	if len(a) == 0 || &a[0] != &b[0] {
		t.Fatalf("feed was encoded again inside one snapshot")
	}
	var feed publicRoomsJSON
	if err := json.Unmarshal(a, &feed); err != nil || feed.Version != version || feed.Rooms == nil {
		t.Fatalf("cached feed %q: %v %+v", a, err, feed)
	}
	w := httptest.NewRecorder()
	s.HTTP().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/rooms", nil))
	if !bytes.Equal(w.Body.Bytes(), a) {
		t.Fatalf("response %q, want the cached bytes %q", w.Body, a)
	}
}

func TestPublicRoomsFields(t *testing.T) {
	s := NewServer(10, false)
	s.publicRooms = true
	clk := &fakeClock{t: time.Unix(2000, 0)}
	s.statsCache = &snapshotCache{ttl: statusSnapshotTTL, now: clk.now}
	now := time.Now()
	alice := &client{onlineID: "alice", commID: "NPWR01569_00", udpPort: 3658, rttAt: now, rttMs: 24}
	bob := &client{onlineID: "bob"}
	private := &client{onlineID: "private-member"}
	s.clients[1], s.clients[2], s.clients[3] = alice, bob, private
	s.rooms[12] = &room{id: 12, commID: "NPWR00001_00", max: 4, members: []*member{{c: bob}}, created: now}
	s.rooms[9] = &room{id: 9, commID: alice.commID, max: 8, members: []*member{{c: alice}, {c: bob}}, created: now, compatKey: "b7-3f9a"}
	s.rooms[4] = &room{id: 4, commID: "NPWR00001_00", max: 4, members: []*member{{c: private}}, created: now, code: "ABC23456"}
	h := s.HTTP()
	read := func(path string, dst any) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	var stats, feed map[string]json.RawMessage
	read("/api/stats", &stats)
	delete(s.clients, 1)
	delete(s.rooms, 9)
	clk.add(statusSnapshotTTL / 2)
	read("/api/rooms", &feed)
	if len(feed) != 3 || feed["rooms"] == nil || string(feed["clients"]) != "3" ||
		string(feed["version"]) != string(stats["version"]) || feed["version"] == nil {
		t.Fatalf("unexpected feed fields: %s", feed)
	}
	var statsRooms, publicRooms []map[string]json.RawMessage
	if err := json.Unmarshal(stats["rooms"], &statsRooms); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(feed["rooms"], &publicRooms); err != nil {
		t.Fatal(err)
	}
	if len(publicRooms) != 2 || len(statsRooms) != 2 || string(publicRooms[0]["id"]) != "9" ||
		string(publicRooms[1]["id"]) != "12" || string(publicRooms[0]["members"]) != `["alice","bob"]` ||
		string(publicRooms[0]["compat_key"]) != `"b7-3f9a"` || string(publicRooms[1]["compat_key"]) != `""` {
		t.Fatalf("unexpected public rooms or order: %s", feed["rooms"])
	}
	for i, r := range publicRooms {
		want := make(map[string]json.RawMessage)
		for _, key := range []string{"id", "title", "label", "max", "members", "tags", "signed_in", "age", "compat_key"} {
			want[key] = statsRooms[i][key]
		}
		if !reflect.DeepEqual(r, want) {
			t.Errorf("room %d fields differ from the allowed /api/stats fields: %s", i, r)
		}
	}

	delete(s.rooms, 12)
	clk.add(statusSnapshotTTL / 2)
	read("/api/rooms", &feed)
	if string(feed["rooms"]) != "[]" || string(feed["clients"]) != "2" {
		t.Errorf("after cache expiry: got %s, want an empty room list and two clients", feed)
	}
	delete(s.clients, 2)
	if n := statsClients(t, h); n != 2 {
		t.Errorf("/api/stats after public refresh: got %d clients, want 2", n)
	}
}

func TestReachable(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:36101": false,
		"localhost:36101": false,
		"[::1]:36101":     false,
		":36101":          true,
		"0.0.0.0:36101":   true,
		"192.168.1.5:80":  true,
	} {
		if got := reachable(addr); got != want {
			t.Errorf("reachable(%q) = %v, want %v", addr, got, want)
		}
	}
}
