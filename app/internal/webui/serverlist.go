package webui

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/undecuple/re-psn/app/internal/config"
	"github.com/undecuple/re-psn/app/internal/games"
	"github.com/undecuple/re-psn/app/internal/history"
	"github.com/undecuple/re-psn/app/internal/servers"
	"github.com/undecuple/re-psn/app/internal/tui"
)

const (
	checkTimeout  = 5 * time.Second
	checkParallel = 4
)

// Check is the last result of asking one saved server. It lives in memory only; the check history package keeps a short
// list of finished results on this computer, and nothing else is written to disk.
type Check struct {
	Status      string  `json:"status"` // unchecked, reachable or unavailable
	CheckedAt   int64   `json:"checked_at"`
	RoundTripMS float64 `json:"round_trip_ms"`
	Rooms       int     `json:"rooms"`
	NoRoomList  bool    `json:"no_room_list"` // reachable, but the check read no room list (a game-connection check without a title)
}

// ServerRow is one saved server as the page sees it.
type ServerRow struct {
	servers.Entry
	Local   bool           `json:"local"` // a loopback, private or link-local address, named literally
	Check   Check          `json:"check"`
	History HistorySummary `json:"history"`
}

// HistorySummary is what the stored check history says about one saved server, for the page. It holds counts, round trips
// and the newest check's time only: never an address, a room title or an error. With no history every number is 0.
type HistorySummary struct {
	Checks    int      `json:"checks"`
	Reachable int      `json:"reachable"`
	BestMS    int      `json:"best_ms"`  // 0 when no check was reachable
	WorstMS   int      `json:"worst_ms"` // 0 when no check was reachable
	LastAt    int64    `json:"last_at"`  // newest check, Unix milliseconds; 0 when none
	Last      [][2]int `json:"last"`     // [status, ms] of up to history.MaxSamples checks, oldest first; status 1 reachable, 0 not
}

// historySummary computes the page's summary of one server from its stored samples. The caller holds st.mu.
func (st *serverStore) historySummary(key string) HistorySummary {
	out := HistorySummary{Last: [][2]int{}}
	if st.hist == nil {
		return out
	}
	sum, samples := st.hist.Summary(key), st.hist.Samples(key)
	out.Checks, out.Reachable, out.BestMS, out.WorstMS = sum.Count, sum.Reachable, sum.BestMS, sum.WorstMS
	if len(samples) > history.MaxSamples {
		samples = samples[len(samples)-history.MaxSamples:]
	}
	for _, s := range samples {
		out.Last = append(out.Last, [2]int{s.Status, s.MS})
	}
	if n := len(samples); n > 0 {
		out.LastAt = samples[n-1].Time * 1000
	}
	return out
}

// ServerList is the saved-servers part of the app state. Error is set when servers.json is unreadable: the list is then
// empty and read-only, and the file is left as it is.
type ServerList struct {
	Entries      []ServerRow `json:"entries"`
	Error        string      `json:"error"`
	Max          int         `json:"max"`
	HistoryError string      `json:"history_error"` // set when the check history file is not used this session
}

// serverStore holds the list. Its mutex is separate from Server.mu so a slow save never blocks the state snapshot.
type serverStore struct {
	mu       sync.Mutex
	path     string
	list     *servers.List
	err      error
	checks   map[string]Check
	partners *partnerPoller

	// Check history on this computer. hist is nil, and nothing is read or written, when the history file is unreadable or
	// from a newer app (histErr says which); the file is then left as it is. histDirty marks results not yet saved.
	hist      *history.Store
	histPath  string
	histErr   error
	histDirty bool
	histSeq   uint64 // numbers each rendered snapshot; guarded by mu
	// histUnsaved is set when the newest history write failed and cleared when a later one succeeds; the panel says so.
	histUnsaved bool

	// The disk write runs under wmu alone, never under mu, so the state snapshot never waits on the disk. histWritten is
	// the newest snapshot number written; an older snapshot arriving late is skipped instead of overwriting a newer one.
	wmu         sync.Mutex
	histWritten uint64
	save        func(path string, data []byte) error // history.WriteFile unless a test swaps it
}

func newServerStore(configPath string) *serverStore {
	st := &serverStore{path: servers.PathFor(configPath), checks: map[string]Check{}, save: history.WriteFile}
	st.list, st.err = servers.Load(st.path)
	if st.list == nil {
		st.list = &servers.List{}
	}
	st.partners = newPartnerPoller(st)
	st.histPath = history.PathFor(configPath)
	st.hist, st.histErr = history.Load(st.histPath)
	// Keys that no saved server has any more (servers.json restored or edited outside the app) must not fill the cap.
	if st.hist != nil && st.err == nil {
		st.pruneHistory()
		_ = st.flush()
	}
	return st
}

func (st *serverStore) view() ServerList {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := ServerList{Entries: []ServerRow{}, Max: servers.MaxEntries}
	if st.err != nil {
		out.Error = "Saved servers could not be read; the file was left unchanged"
		return out
	}
	out.HistoryError = st.historyProblem()
	for _, e := range st.list.Entries {
		key := servers.Key(e)
		c, ok := st.checks[key]
		if !ok {
			c = Check{Status: "unchecked"}
		}
		out.Entries = append(out.Entries, ServerRow{Entry: e, Local: servers.LocalNetwork(e), Check: c, History: st.historySummary(key)})
	}
	return out
}

// historyProblem is one plain sentence when the history file is not used this session or the last save failed, or "".
// The caller holds st.mu.
func (st *serverStore) historyProblem() string {
	switch {
	case st.hist != nil && st.histUnsaved:
		return "Check history could not be saved on this computer. The app tries again after the next Check or change to the list."
	case st.hist != nil:
		return ""
	case errors.Is(st.histErr, history.ErrNewer):
		return "Check history was made by a newer app and is not used."
	default:
		return "Check history could not be read, so it is not used; the file was left unchanged."
	}
}

// clearHistory deletes the stored check results of one saved server (key), or of every server when all is set, and writes
// the history file. The saved list and servers.json are not touched. A failed write is not an error: the history is
// cleared in memory, the next successful flush saves that, and until then the panel says it could not be saved.
func (st *serverStore) clearHistory(all bool, key string) error {
	st.mu.Lock()
	if st.err != nil {
		st.mu.Unlock()
		return errors.New("Saved servers could not be read; fix or remove servers.json first")
	}
	if st.hist == nil {
		msg := st.historyProblem()
		st.mu.Unlock()
		return errors.New(msg)
	}
	if !all && st.list.Index(key) < 0 {
		st.mu.Unlock()
		return errors.New("That server is not in the list")
	}
	if all {
		if st.hist.Prune(nil) {
			st.histDirty = true
		}
	} else if len(st.hist.Samples(key)) > 0 {
		st.hist.Forget(key)
		st.histDirty = true
	}
	st.mu.Unlock()
	_ = st.flush()
	return nil
}

// edit applies change to a copy of the list and replaces the file before the live list, so a failed save changes nothing.
func (st *serverStore) edit(change func(*servers.List) error) error {
	err := st.editLocked(change)
	_ = st.flush() // outside st.mu: the history disk write never holds the list
	return err
}

func (st *serverStore) editLocked(change func(*servers.List) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.err != nil {
		return errors.New("Saved servers could not be read; fix or remove servers.json first")
	}
	next := &servers.List{Entries: append([]servers.Entry(nil), st.list.Entries...)}
	if err := change(next); err != nil {
		return errors.New(sentence(err.Error()))
	}
	if err := servers.Save(st.path, next); err != nil {
		return errors.New("Saved servers could not be written")
	}
	kept := map[string]Check{}
	for _, e := range next.Entries {
		if c, ok := st.checks[servers.Key(e)]; ok {
			kept[servers.Key(e)] = c
		}
	}
	st.list, st.checks = next, kept
	st.partners.updateEntries()
	st.pruneHistory()
	return nil
}

// pruneHistory drops the history of servers no longer in the list, which covers remove, an address edit and an import
// that replaces entries. Keys are the servers.Key form, so a rename keeps its history. The caller holds st.mu; the
// changed history is written by flush after the lock is released.
func (st *serverStore) pruneHistory() {
	if st.hist == nil {
		return
	}
	live := make([]string, 0, len(st.list.Entries))
	for _, e := range st.list.Entries {
		live = append(live, servers.Key(e))
	}
	if st.hist.Prune(live) {
		st.histDirty = true
	}
}

// flush writes the history if it changed. A failed write is reported but is not an error for a Check: the Check result
// stands and the history stays in memory for this session, marked unsaved so the next flush tries again. The snapshot is
// rendered under st.mu; the write happens after it is released.
func (st *serverStore) flush() error {
	st.mu.Lock()
	if st.hist == nil || !st.histDirty {
		st.mu.Unlock()
		return nil
	}
	data, err := st.hist.Marshal()
	if err != nil {
		st.mu.Unlock()
		return err
	}
	st.histSeq++
	seq, path, save := st.histSeq, st.histPath, st.save
	st.histDirty = false
	st.mu.Unlock()

	st.wmu.Lock()
	var werr error
	if seq > st.histWritten { // otherwise a newer snapshot is already on disk
		werr = save(path, data)
		if werr == nil {
			st.histWritten = seq
		}
		// Still under wmu, so the flag follows the newest write. The lock order is always wmu, then mu.
		st.mu.Lock()
		st.histUnsaved = werr != nil
		if werr != nil {
			st.histDirty = true
		}
		st.mu.Unlock()
	}
	st.wmu.Unlock()
	return werr
}

// sentence capitalizes an error from the servers package for display, like the app's other messages.
func sentence(msg string) string {
	if msg == "" {
		return msg
	}
	r, n := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(r)) + msg[n:]
}

func (st *serverStore) find(key string) (servers.Entry, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if i := st.list.Index(key); i >= 0 {
		return st.list.Entries[i], true
	}
	return servers.Entry{}, false
}

// hasAddress reports whether a saved server has this game server address, with or without a status URL.
func (st *serverStore) hasAddress(server string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, e := range st.list.Entries {
		if e.Server == server {
			return true
		}
	}
	return false
}

func (st *serverStore) record(key string, c Check) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.list.Index(key) >= 0 {
		st.checks[key] = c
		st.addHistory(key, c)
	}
}

// addHistory adds a finished Check to the history in memory; flush saves it. The caller holds st.mu.
func (st *serverStore) addHistory(key string, c Check) {
	if st.hist == nil || (c.Status != "reachable" && c.Status != "unavailable") {
		return
	}
	s := history.Sample{Time: c.CheckedAt / 1000, Status: history.Unavailable, Rooms: history.NoRooms}
	if c.Status == "reachable" {
		s.Status, s.MS = history.Reachable, int(min(max(c.RoundTripMS, 0), history.MaxMS)+0.5)
		if !c.NoRoomList {
			s.Rooms = min(max(c.Rooms, 0), history.MaxRooms)
		}
	}
	if st.hist.Add(key, s) {
		st.histDirty = true
	}
}

// probe asks one saved server. It never sends the Play status token: that file belongs to the Play target only. record is
// false when the caller went away first, so a cancelled probe never overwrites an earlier result. A panic in a fetcher is
// an unavailable server, not a crashed app: probes run in goroutines that net/http does not guard.
func (s *Server) probe(parent context.Context, e servers.Entry) (c Check, record bool) {
	ctx, cancel := context.WithTimeout(parent, checkTimeout)
	defer cancel()
	defer func() {
		if recover() != nil {
			c, record = Check{Status: "unavailable", CheckedAt: time.Now().UnixMilli()}, parent.Err() == nil
		}
	}()
	snap, err := s.fetch.Fetch(ctx, tui.Query{Server: e.Server, StatusURL: e.StatusURL})
	if parent.Err() != nil {
		return Check{}, false
	}
	c = Check{Status: "reachable", CheckedAt: time.Now().UnixMilli(), RoundTripMS: float64(snap.RTT) / float64(time.Millisecond)}
	if err != nil {
		return Check{Status: "unavailable", CheckedAt: c.CheckedAt}, true
	}
	if snap.HTTP != nil {
		c.Rooms = len(snap.HTTP.Rooms)
	} else {
		c.Rooms = len(snap.Rooms.Rooms)
		// The probe sets no title, so the game connection says HELLO only and never asks for rooms.
		c.NoRoomList = len(snap.Rooms.Rooms) == 0
	}
	return c, true
}

// recordProbe asks one server and keeps the result in memory. The history is saved by the caller with flush, so a batch
// writes it once.
func (s *Server) recordProbe(ctx context.Context, e servers.Entry) {
	if c, ok := s.probe(ctx, e); ok {
		s.servers.record(servers.Key(e), c)
	}
}

func (s *Server) probeAndRecord(ctx context.Context, e servers.Entry) {
	s.recordProbe(ctx, e)
	_ = s.servers.flush()
}

// checkAll probes every entry, a few at a time. The caller holds the app action slot, so two runs never overlap.
func (s *Server) checkAll(ctx context.Context, entries []servers.Entry) {
	slots := make(chan struct{}, checkParallel)
	var wg sync.WaitGroup
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(e servers.Entry) {
			defer func() { <-slots; wg.Done() }()
			s.recordProbe(ctx, e)
		}(e)
	}
	wg.Wait()
	_ = s.servers.flush()
}

type serverRef struct {
	Server    string `json:"server"`
	StatusURL string `json:"status_url"`
}

func (s *Server) serverAction(w http.ResponseWriter, r *http.Request) error {
	if err := s.role(false); err != nil {
		return err
	}
	switch r.URL.Path {
	case "/api/servers/add":
		// The form sends the original address pair when editing an entry in place.
		var q struct {
			servers.Entry
			Replace *serverRef `json:"replace"`
			Partner *bool      `json:"partner"`
		}
		if err := decode(r, &q); err != nil {
			return err
		}
		// An edit that changes the address pair changes the entry's key; the games that use it follow it to the new pair.
		var oldKey, newKey string
		var moved servers.Entry
		if q.Replace != nil {
			oldKey = servers.Key(servers.Normalize(servers.Entry{Server: q.Replace.Server, StatusURL: q.Replace.StatusURL}))
			moved = servers.Normalize(q.Entry)
			newKey = servers.Key(moved)
			if newKey != oldKey && s.games.uses(oldKey) && !games.PlainServer(moved.Server) {
				return errors.New("A game uses this server, and a game's server must be a plain host name or address and a port; remove or change that game first")
			}
		}
		err := s.servers.edit(func(l *servers.List) error {
			e := q.Entry
			if q.Partner != nil {
				e.Partner = *q.Partner
			}
			if q.Replace == nil {
				return l.Add(e)
			}
			original := servers.Normalize(servers.Entry{Server: q.Replace.Server, StatusURL: q.Replace.StatusURL})
			i := l.Index(servers.Key(original))
			if i < 0 {
				return errors.New("that server is not in the list")
			}
			if q.Partner == nil {
				e.Partner = l.Entries[i].Partner
			}
			e = servers.Normalize(e)
			if err := servers.Validate(e); err != nil {
				return err
			}
			if j := l.Index(servers.Key(e)); j >= 0 && j != i {
				return errors.New("that server is already in the list")
			}
			l.Entries[i] = e
			return nil
		})
		if err != nil || q.Replace == nil || newKey == oldKey {
			return err
		}
		if err := s.games.repoint(oldKey, moved); err != nil {
			return errors.New("The server was saved, but the games that use it could not be updated: " + err.Error())
		}
		return nil
	case "/api/servers/remove":
		var q serverRef
		if err := decode(r, &q); err != nil {
			return err
		}
		return s.servers.edit(func(l *servers.List) error {
			if !l.Remove(servers.Key(servers.Normalize(servers.Entry{Server: q.Server, StatusURL: q.StatusURL}))) {
				return errors.New("That server is not in the list")
			}
			return nil
		})
	case "/api/servers/check":
		var q serverRef
		if err := decode(r, &q); err != nil {
			return err
		}
		key := servers.Key(servers.Normalize(servers.Entry{Server: q.Server, StatusURL: q.StatusURL}))
		e, ok := s.servers.find(key)
		if !ok {
			return errors.New("That server is not in the list")
		}
		s.probeAndRecord(r.Context(), e)
		return nil
	case "/api/servers/check-all":
		if err := decode(r, &struct{}{}); err != nil {
			return err
		}
		s.servers.mu.Lock()
		entries := append([]servers.Entry(nil), s.servers.list.Entries...)
		s.servers.mu.Unlock()
		// A full batch outlasts the usual write limit: 64 silent servers take 16 rounds of 4 at 5 s each.
		rounds := (len(entries) + checkParallel - 1) / checkParallel
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Duration(rounds)*checkTimeout + uiWriteTimeout)); err != nil {
			return errors.New("Check all cannot run here")
		}
		s.checkAll(r.Context(), entries)
		return nil
	case "/api/servers/use":
		var q serverRef
		if err := decode(r, &q); err != nil {
			return err
		}
		e, ok := s.servers.find(servers.Key(servers.Normalize(servers.Entry{Server: q.Server, StatusURL: q.StatusURL})))
		if !ok {
			return errors.New("That server is not in the list")
		}
		return s.useServer(e)
	case "/api/servers/preview", "/api/servers/import":
		var q struct {
			File string `json:"file"`
		}
		if err := decode(r, &q); err != nil {
			return err
		}
		other, err := servers.Parse(strings.NewReader(q.File))
		if err != nil {
			return errors.New("That is not a saved servers file: " + err.Error())
		}
		for i := range other.Entries {
			other.Entries[i].Partner = false
		}
		if r.URL.Path == "/api/servers/preview" {
			s.servers.mu.Lock()
			trial := &servers.List{Entries: append([]servers.Entry(nil), s.servers.list.Entries...)}
			bad := s.servers.err
			s.servers.mu.Unlock()
			if bad != nil {
				return errors.New("Saved servers could not be read; fix or remove servers.json first")
			}
			added, skipped := trial.Merge(other.Entries)
			writeJSON(w, map[string]int{"total": len(other.Entries), "add": added, "skip": skipped})
			return errNoState
		}
		// Import adds entries and contacts nothing: they stay "Not checked" until Check is pressed.
		return s.servers.edit(func(l *servers.List) error {
			if added, _ := l.Merge(other.Entries); added == 0 {
				return errors.New("nothing new to import")
			}
			return nil
		})
	case "/api/servers/clear-history":
		// Deletes stored check results only: the saved list, servers.json and the latest results in memory stay.
		var q struct {
			All       bool   `json:"all"`
			Server    string `json:"server"`
			StatusURL string `json:"status_url"`
		}
		if err := decode(r, &q); err != nil {
			return err
		}
		if q.All == (q.Server != "" || q.StatusURL != "") {
			return errors.New("Choose one server or all servers")
		}
		return s.servers.clearHistory(q.All, servers.Key(servers.Normalize(servers.Entry{Server: q.Server, StatusURL: q.StatusURL})))
	case "/api/servers/export":
		if err := decode(r, &struct{}{}); err != nil {
			return err
		}
		s.servers.mu.Lock()
		b, err := s.servers.list.Marshal()
		bad := s.servers.err
		s.servers.mu.Unlock()
		if err != nil || bad != nil {
			return errors.New("Saved servers could not be exported")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="re-psn-servers.json"`)
		w.Write(b)
		return errNoState
	}
	return errors.New("Unknown app action")
}

// errNoState tells actionRequest the route already wrote its own response.
var errNoState = errors.New("response written")

// useServer makes a saved entry the Play target. Like the Settings route, it forgets the status token file when the
// status URL changes, so a token trusted for one endpoint is never sent to another.
func (s *Server) useServer(e servers.Entry) error { return s.useServerAs(e, "") }

// useServerAs is useServer that also sets the online ID when playerName is not empty; an empty one leaves the saved ID alone.
func (s *Server) useServerAs(e servers.Entry, playerName string) error {
	s.mu.Lock()
	next := *s.file
	old := s.file.Settings
	s.mu.Unlock()
	next.Server, next.StatusURL = e.Server, e.StatusURL
	if playerName != "" {
		next.Name = playerName
	}
	if old.StatusURL != next.StatusURL {
		next.StatusTokenFile = ""
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if err := config.Save(s.opts.ConfigPath, &next); err != nil {
		return errors.New("App settings could not be saved")
	}
	s.mu.Lock()
	s.file = &next
	s.lan = []LANServer{}
	if old.Server != next.Server || old.StatusURL != next.StatusURL {
		s.play = Play{Status: "unchecked", Rooms: []Room{}, Boards: []Board{}}
	}
	s.mu.Unlock()
	return nil
}
