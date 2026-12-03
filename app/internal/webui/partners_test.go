package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/undecuple/re-psn/app/internal/servers"
	"github.com/undecuple/re-psn/app/internal/tui"
)

var watchedServer = servers.Entry{
	Name: "Watched server", Server: "game.example:36100", StatusURL: "https://status.example", Partner: true,
}

func partnerTestServer(t *testing.T, entries []servers.Entry, fetch func(context.Context, string) (tui.PartnerFeed, error)) *Server {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "re-psn.ini")
	if err := servers.Save(servers.PathFor(path), &servers.List{Entries: entries}); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{ConfigPath: path, ProfileDir: filepath.Join(dir, "profile")})
	if err != nil {
		t.Fatal(err)
	}
	s.authority = "127.0.0.1:12345"
	s.file.Mode = "play"
	p := s.servers.partners
	start := time.Now()
	p.now = func() time.Time { return time.Unix(1000, 0).Add(time.Since(start)) }
	p.jitter = func() time.Duration { return 0 }
	p.fetch = fetch
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.run(s.ctx)
	}()
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		<-done
	})
	return s
}

func partnerRequest(t *testing.T, s *Server, method, route, body, token string, want int) []byte {
	t.Helper()
	r := httptest.NewRequest(method, "http://"+s.authority+route, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:54321"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handle(w, r)
	if w.Code != want {
		t.Fatalf("%s status = %d, want %d: %s", route, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}

func partnerStateJSON(t *testing.T, s *Server) json.RawMessage {
	t.Helper()
	var state struct{ Partners json.RawMessage }
	if err := json.Unmarshal(partnerRequest(t, s, "GET", "/api/state", "", s.token, 200), &state); err != nil {
		t.Fatal(err)
	}
	return state.Partners
}

func keepPartnerPageOpen(s *Server, duration time.Duration) {
	for duration > 0 {
		s.servers.partners.pageRead()
		step := min(4*time.Second, duration)
		time.Sleep(step)
		synctest.Wait()
		duration -= step
	}
}

func TestPartnerPollerSkipsUncheckedServers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unchecked := watchedServer
		unchecked.Partner = false
		calls := 0
		s := partnerTestServer(t, []servers.Entry{unchecked}, func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{}, nil
		})
		if got := string(partnerStateJSON(t, s)); got != "[]" {
			t.Fatalf("partners = %s, want empty array", got)
		}
		keepPartnerPageOpen(s, time.Minute)
		if calls != 0 {
			t.Fatalf("unchecked server got %d fetches", calls)
		}
	})
}

func TestPartnerPollerStopsWhenPageIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{}, nil
		})
		partnerRequest(t, s, "GET", "/api/state", "", "wrong", 401)
		_ = s.state() // Action responses assemble state too, but only the GET is a heartbeat.
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls != 0 {
			t.Fatalf("fetches before the first authorized GET = %d", calls)
		}
		partnerStateJSON(t, s)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("fetches immediately after first GET = %d, want 1", calls)
		}
		keepPartnerPageOpen(s, 15*time.Second) // Last heartbeat is at +12s, so it expires at +27s.
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("fetches after page stopped reading = %d, want 1", calls)
		}
		partnerStateJSON(t, s)
		synctest.Wait()
		if calls != 2 {
			t.Fatalf("fetches on returning to the page = %d, want 2", calls)
		}
	})
}

func TestPartnerPollerCancelsOnIdleAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelled := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(ctx context.Context, _ string) (tui.PartnerFeed, error) {
			<-ctx.Done()
			cancelled++
			return tui.PartnerFeed{}, ctx.Err()
		})
		partnerStateJSON(t, s)
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if cancelled != 1 {
			t.Fatalf("cancelled requests after heartbeat expired = %d, want 1", cancelled)
		}
		partnerStateJSON(t, s)
		synctest.Wait()
		s.cancel()
		synctest.Wait()
		if cancelled != 2 {
			t.Fatalf("cancelled requests after shutdown = %d, want 2", cancelled)
		}
	})
}

func TestPartnerPollerCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{Clients: (calls - 1) / 2}, nil
		})
		p := s.servers.partners
		p.store.mu.Lock()
		jitter := time.Duration(0)
		p.jitter = func() time.Duration {
			j := jitter
			jitter = 5 * time.Second
			return j
		}
		p.store.mu.Unlock()
		partnerStateJSON(t, s)
		synctest.Wait()
		expectPartnerDelays(t, s, &calls, 30*time.Second, 60*time.Second, 35*time.Second, 60*time.Second)
	})
}

func expectPartnerDelays(t *testing.T, s *Server, calls *int, delays ...time.Duration) {
	t.Helper()
	for i, delay := range delays {
		want := *calls
		keepPartnerPageOpen(s, delay-time.Millisecond)
		if *calls != want {
			t.Fatalf("interval %d: fetched before %s, calls = %d, want %d", i+1, delay, *calls, want)
		}
		keepPartnerPageOpen(s, time.Millisecond)
		if *calls != want+1 {
			t.Fatalf("interval %d: no fetch at %s, calls = %d, want %d", i+1, delay, *calls, want+1)
		}
	}
}

func TestPartnerPollerBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			if calls == 5 {
				return tui.PartnerFeed{}, nil
			}
			return tui.PartnerFeed{}, errors.New("down")
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		if got := s.state().Partners[0]; got.Status != "unavailable" || got.CheckedAt != 0 {
			t.Fatalf("first failed feed = %+v", got)
		}
		expectPartnerDelays(t, s, &calls, time.Minute, 2*time.Minute, 5*time.Minute, 5*time.Minute, 30*time.Second, time.Minute)
	})
}

func TestPartnerBackoffFloorAfterRechecking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{}, nil
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		for _, checked := range []bool{false, true} {
			body := fmt.Sprintf(`{"name":"Watched server","server":"game.example:36100","status_url":"https://status.example","replace":{"server":"game.example:36100","status_url":"https://status.example"},"partner":%t}`, checked)
			partnerRequest(t, s, "POST", "/api/servers/add", body, s.token, 200)
		}
		synctest.Wait()
		if got := s.state().Partners[0]; got.Status != "not_checked" || calls != 1 {
			t.Fatalf("rechecked feed = %+v, calls = %d", got, calls)
		}
		expectPartnerDelays(t, s, &calls, 15*time.Second)
	})
}

func TestPartnerPollerSingleFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entries := make([]servers.Entry, 6)
		calls := make(chan string, 20)
		release := make(map[string]chan struct{})
		for i := range entries {
			e := watchedServer
			e.Server = "game.example:" + strconv.Itoa(36100+i)
			if i != 1 {
				e.StatusURL += "/" + strconv.Itoa(i)
			} else {
				e.StatusURL = entries[0].StatusURL // Two saved entries use one status page.
			}
			entries[i] = e
			release[e.StatusURL] = make(chan struct{})
		}
		s := partnerTestServer(t, entries, func(ctx context.Context, url string) (tui.PartnerFeed, error) {
			calls <- url
			select {
			case <-release[url]:
			case <-ctx.Done():
			}
			return tui.PartnerFeed{}, ctx.Err()
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		keepPartnerPageOpen(s, 40*time.Second)
		if len(calls) != 4 {
			t.Fatalf("started %d fetches while first requests held their slots, want 4", len(calls))
		}
		started := make(map[string]bool)
		for range 4 {
			url := <-calls
			if started[url] {
				t.Fatalf("overlapping fetches to %s", url)
			}
			started[url] = true
		}
		close(release[entries[2].StatusURL])
		synctest.Wait()
		if len(calls) != 1 {
			t.Fatalf("started %d fetches when one slot opened, want 1", len(calls))
		}
		if url := <-calls; url != entries[5].StatusURL {
			t.Fatalf("next fetch went to %s, want %s", url, entries[5].StatusURL)
		}
	})
}

func TestPartnerChangesDropFeedAndCancelFetch(t *testing.T) {
	for _, tc := range []struct {
		name, route, body string
		stillWatched      bool
	}{
		{"uncheck", "/api/servers/add", `{"name":"Watched server","server":"game.example:36100","status_url":"https://status.example","replace":{"server":"game.example:36100","status_url":"https://status.example"},"partner":false}`, false},
		{"remove", "/api/servers/remove", `{"server":"game.example:36100","status_url":"https://status.example"}`, false},
		{"rename", "/api/servers/add", `{"name":"Renamed","server":"game.example:36100","status_url":"https://status.example","replace":{"server":"game.example:36100","status_url":"https://status.example"}}`, true},
		{"game address", "/api/servers/add", `{"name":"Watched server","server":"new.example:36100","status_url":"https://status.example","replace":{"server":"game.example:36100","status_url":"https://status.example"}}`, true},
		{"status URL", "/api/servers/add", `{"name":"Watched server","server":"game.example:36100","status_url":"https://other.example","replace":{"server":"game.example:36100","status_url":"https://status.example"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cancelled := make(chan struct{})
				oldCalls := 0
				s := partnerTestServer(t, []servers.Entry{watchedServer}, func(ctx context.Context, url string) (tui.PartnerFeed, error) {
					if url == watchedServer.StatusURL {
						oldCalls++
						if oldCalls == 1 {
							return tui.PartnerFeed{Clients: 7}, nil
						}
						if oldCalls == 2 {
							<-ctx.Done()
							close(cancelled)
							return tui.PartnerFeed{Clients: 9}, nil // A cancelled response must be discarded.
						}
					}
					<-ctx.Done()
					return tui.PartnerFeed{}, ctx.Err()
				})
				partnerStateJSON(t, s)
				synctest.Wait()
				keepPartnerPageOpen(s, 30*time.Second)
				if oldCalls != 2 || s.state().Partners[0].Clients != 7 {
					t.Fatal("expected the first feed and a second request in flight")
				}
				partnerRequest(t, s, "POST", tc.route, tc.body, s.token, 200)
				synctest.Wait()
				select {
				case <-cancelled:
				default:
					t.Fatal("superseded request was not cancelled")
				}
				got := s.state().Partners
				if tc.stillWatched {
					if len(got) != 1 || got[0].Status != "not_checked" || got[0].Clients != 0 {
						t.Fatalf("edited entry retained old data: %+v", got)
					}
				} else if len(got) != 0 {
					t.Fatalf("removed or unchecked entry retained a feed: %+v", got)
				}
				if tc.name == "rename" || tc.name == "game address" {
					expectPartnerDelays(t, s, &oldCalls, 15*time.Second)
				} else {
					keepPartnerPageOpen(s, time.Minute)
					if oldCalls != 2 {
						t.Fatalf("old target polled again: %d total calls", oldCalls)
					}
				}
			})
		})
	}
}

func TestPartnerStateAgeAndJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(_ context.Context, url string) (tui.PartnerFeed, error) {
			if url != watchedServer.StatusURL {
				t.Errorf("fetch URL = %q", url)
			}
			calls++
			if calls > 1 {
				return tui.PartnerFeed{}, errors.New("down")
			}
			return tui.PartnerFeed{
				Version: "ignored", Clients: 2, More: true,
				Rooms: []tui.PartnerRoom{{ID: 7, Title: "TITLE01", Label: "Title", Max: 4, Current: 1, Members: []string{"one"}, Age: "1s"}},
			}, nil
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		reachable := `[{"name":"Watched server","server":"game.example:36100","status_url":"` + watchedServer.StatusURL + `","status":"reachable","checked_at":1000000,"clients":2,"rooms":[{"id":7,"title":"TITLE01","label":"Title","max":4,"current":1,"members":["one"],"age":"1s"}],"more":true}]`
		keepPartnerPageOpen(s, 30*time.Second)
		if calls != 2 {
			t.Fatalf("fetches before checking the last good answer = %d, want 2", calls)
		}
		if got := string(partnerStateJSON(t, s)); got != reachable {
			t.Fatalf("partners = %s, want %s", got, reachable)
		}
		time.Sleep(90 * time.Second)
		synctest.Wait()
		if got := s.state().Partners[0].Status; got != "reachable" {
			t.Fatalf("status exactly at 2 minutes = %q", got)
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		encoded, err := json.Marshal(s.state().Partners)
		want := strings.Replace(reachable, "reachable", "out_of_date", 1)
		if err != nil || string(encoded) != want {
			t.Fatalf("stale partners = %s, err = %v, want %s", encoded, err, want)
		}
	})
}

func TestPartnerStateNeverWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := partnerTestServer(t, []servers.Entry{watchedServer}, func(context.Context, string) (tui.PartnerFeed, error) {
			return tui.PartnerFeed{Clients: 1}, nil
		})
		dir := filepath.Dir(s.opts.ConfigPath)
		type fileSnapshot struct {
			data string
			mod  time.Time
		}
		snapshot := func() map[string]fileSnapshot {
			files := make(map[string]fileSnapshot)
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				var data []byte
				if !d.IsDir() {
					data, err = os.ReadFile(path)
				}
				files[path] = fileSnapshot{data: string(data), mod: info.ModTime()}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return files
		}
		before := snapshot()
		partnerStateJSON(t, s)
		keepPartnerPageOpen(s, time.Minute)
		if got := s.state().Partners[0]; got.Status != "reachable" || got.Clients != 1 {
			t.Fatalf("poll did not populate the in-memory feed: %+v", got)
		}
		if after := snapshot(); !reflect.DeepEqual(after, before) {
			t.Fatalf("settings folder changed after polling: before %v, after %v", before, after)
		}
	})
}

func TestPartnerStateKeepsSnapshotWithinLimit(t *testing.T) {
	room := tui.PartnerRoom{Label: strings.Repeat("<", 64), Members: []string{"one"}}
	state := State{Partners: []PartnerFeed{{Name: "First", Rooms: []tui.PartnerRoom{room}}, {Name: "Second", Rooms: []tui.PartnerRoom{room}}}}
	one := state
	one.Partners = []PartnerFeed{state.Partners[0], {Name: "Second", Rooms: []tui.PartnerRoom{}}}
	limit, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := marshalStateWithRoomBudget(state, len(limit))
	if err != nil || len(raw) > len(limit) {
		t.Fatalf("bounded state size = %d, limit = %d, err = %v", len(raw), len(limit), err)
	}
	if !bytes.Contains(raw, []byte(`"rooms":[],"more":true`)) {
		t.Fatalf("missing omitted-room marker: %s", raw)
	}
	var got State
	if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got.Partners[0], state.Partners[0]) || !got.Partners[1].More {
		t.Fatalf("bounded feeds = %+v, err = %v", got.Partners, err)
	}
}

func TestPartnerDefaultJitterWithinBounds(t *testing.T) {
	p := newPartnerPoller(&serverStore{list: &servers.List{}})
	seen := make(map[time.Duration]bool)
	for range 2000 {
		j := p.jitter()
		if j < 0 || j > partnerJitter {
			t.Fatalf("jitter = %s, want 0 to %s", j, partnerJitter)
		}
		seen[j] = true
	}
	if len(seen) < 2 {
		t.Fatal("jitter never varied")
	}
	if partnerInterval != 30*time.Second || partnerJitter != 5*time.Second || partnerSlow != time.Minute ||
		partnerFloor != 15*time.Second || partnerActivity != 15*time.Second || partnerStale != 2*time.Minute || checkParallel != 4 {
		t.Fatal("poll timings or the parallel limit differ from the documented values")
	}
}

func sharedStatusEntries() []servers.Entry {
	second := watchedServer
	second.Name, second.Server = "Second room list", "game.example:36101"
	return []servers.Entry{watchedServer, second}
}

func TestPartnerPollerSharedStatusPageCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, sharedStatusEntries(), func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{Clients: (calls - 1) / 2}, nil
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("first round asked the shared status page %d times, want 1", calls)
		}
		for _, got := range s.state().Partners {
			if got.Status != "reachable" || got.CheckedAt != 1000000 {
				t.Fatalf("entry sharing the status page did not get its answer: %+v", got)
			}
		}
		expectPartnerDelays(t, s, &calls, 30*time.Second, 60*time.Second, 30*time.Second, 60*time.Second)
	})
}

func TestPartnerPollerSharedStatusPageBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		s := partnerTestServer(t, sharedStatusEntries(), func(context.Context, string) (tui.PartnerFeed, error) {
			calls++
			return tui.PartnerFeed{}, errors.New("down")
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		expectPartnerDelays(t, s, &calls, time.Minute, 2*time.Minute, 5*time.Minute)
		for _, got := range s.state().Partners {
			if got.Status != "unavailable" {
				t.Fatalf("entry sharing a failing status page = %+v", got)
			}
		}
	})
}

func TestPartnerEditKeepsSharedStatusPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		cancelled := 0
		s := partnerTestServer(t, sharedStatusEntries(), func(ctx context.Context, _ string) (tui.PartnerFeed, error) {
			calls++
			if calls == 2 {
				<-ctx.Done()
				cancelled++
				return tui.PartnerFeed{}, ctx.Err()
			}
			return tui.PartnerFeed{Clients: 3}, nil
		})
		partnerStateJSON(t, s)
		synctest.Wait()
		keepPartnerPageOpen(s, 30*time.Second)
		if calls != 2 {
			t.Fatalf("calls = %d, want the second request in flight", calls)
		}
		// Renaming one entry leaves the other watching the same page, so its request continues.
		body := `{"name":"Renamed","server":"game.example:36101","status_url":"https://status.example","replace":{"server":"game.example:36101","status_url":"https://status.example"}}`
		partnerRequest(t, s, "POST", "/api/servers/add", body, s.token, 200)
		synctest.Wait()
		if cancelled != 0 {
			t.Fatal("request for a status page still watched by another entry was cancelled")
		}
		for _, got := range s.state().Partners {
			if got.Status != "reachable" || got.Clients != 3 {
				t.Fatalf("entry on a shared status page lost its answer: %+v", got)
			}
		}
		// Removing the last entry that watches the page cancels its request.
		for _, server := range []string{"game.example:36100", "game.example:36101"} {
			body := `{"server":"` + server + `","status_url":"https://status.example"}`
			partnerRequest(t, s, "POST", "/api/servers/remove", body, s.token, 200)
			synctest.Wait()
		}
		if cancelled != 1 || len(s.state().Partners) != 0 {
			t.Fatalf("after removing both entries: cancelled = %d, partners = %+v", cancelled, s.state().Partners)
		}
	})
}

type pollerTestListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *pollerTestListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *pollerTestListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pollerTestListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}
}

func TestServeStartsPartnerPoller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "re-psn.ini")
		if err := servers.Save(servers.PathFor(path), &servers.List{Entries: []servers.Entry{watchedServer}}); err != nil {
			t.Fatal(err)
		}
		s, err := New(Options{ConfigPath: path, ProfileDir: filepath.Join(dir, "profile")})
		if err != nil {
			t.Fatal(err)
		}
		s.file.Mode = "play"
		var polled []string
		p := s.servers.partners
		p.fetch = func(_ context.Context, url string) (tui.PartnerFeed, error) {
			polled = append(polled, url)
			return tui.PartnerFeed{}, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Serve(ctx, &pollerTestListener{closed: make(chan struct{})}, nil) }()
		synctest.Wait()
		if len(polled) != 0 {
			t.Fatalf("polled %v before the page read state", polled)
		}
		partnerStateJSON(t, s)
		synctest.Wait()
		if len(polled) != 1 || polled[0] != watchedServer.StatusURL {
			t.Fatalf("Serve's poller fetched %v after the state read, want %s once", polled, watchedServer.StatusURL)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
