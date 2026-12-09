package webui

import (
	"errors"
	"net/http"
	"os"
	"reflect"
	"sync"

	"github.com/undecuple/re-psn/app/internal/games"
	"github.com/undecuple/re-psn/app/internal/launch"
	"github.com/undecuple/re-psn/app/internal/servers"
)

// GameRow is one saved game as the page sees it. ServerName is the saved server's name, empty when that server has since
// been removed from the saved list: such a game cannot be used until another server is chosen for it.
type GameRow struct {
	games.Entry
	ServerName string `json:"server_name"`
	LaunchKey  string `json:"launch_key,omitempty"` // games.LaunchKey: the page sends it back with Play
}

// GameList is the games part of the app state. Error is set when games.json is unreadable: the list is then empty and
// read-only, and the file is left as it is. LastUsed maps a title ID to the game the player last started for it with Play,
// only while that game is still in the list with that title and a program; the join-link panel chooses it first.
type GameList struct {
	Entries  []GameRow         `json:"entries"`
	Error    string            `json:"error"`
	Max      int               `json:"max"`
	LastUsed map[string]string `json:"last_used"`
}

// gameStore holds the list. Its mutex is separate from Server.mu so a slow save never blocks the state snapshot. last is
// the game last started per title (games.LastFileName): only a hint, so an unreadable file counts as empty and is replaced
// at the next Play.
type gameStore struct {
	mu       sync.Mutex
	path     string
	list     *games.List
	err      error
	lastPath string
	last     games.LastUsed
}

func newGameStore(configPath string) *gameStore {
	st := &gameStore{path: games.PathFor(configPath), lastPath: games.LastPathFor(configPath)}
	st.list, st.err = games.Load(st.path)
	if st.list == nil {
		st.list = &games.List{}
	}
	if st.last, _ = games.LoadLastUsed(st.lastPath); st.last == nil {
		st.last = games.LastUsed{}
	}
	return st
}

// remember records name as the game last started for title. It is called only after Play started that game, and a
// failure to save is not reported: Play has already done what was asked, and the hint only picks a default.
func (st *gameStore) remember(title, name string) {
	if title == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.err != nil {
		return
	}
	next := st.last.Record(st.list, title, name)
	if reflect.DeepEqual(next, st.last) {
		return
	}
	if err := games.SaveLastUsed(st.lastPath, next); err == nil {
		st.last = next
	}
}

// view lists the games with the names of their saved servers, looked up in saved.
func (st *gameStore) view(saved *serverStore) GameList {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := GameList{Entries: []GameRow{}, Max: games.MaxEntries, LastUsed: map[string]string{}}
	if st.err != nil {
		out.Error = "Games could not be read; the file was left unchanged"
		return out
	}
	out.LastUsed = st.last.Current(st.list)
	for _, e := range st.list.Entries {
		row := GameRow{Entry: e}
		if e.Program != "" {
			row.LaunchKey = games.LaunchKey(e)
		}
		if s, ok := saved.find(games.ServerKey(e)); ok {
			row.ServerName = s.Name
		}
		out.Entries = append(out.Entries, row)
	}
	return out
}

// edit applies change to a copy of the list and replaces the file before the live list, so a failed save changes nothing.
func (st *gameStore) edit(change func(*games.List) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.err != nil {
		return errors.New("Games could not be read; fix or remove games.json first")
	}
	next := &games.List{Entries: append([]games.Entry(nil), st.list.Entries...)}
	if err := change(next); err != nil {
		return errors.New(sentence(err.Error()))
	}
	if err := games.Save(st.path, next); err != nil {
		return errors.New("Games could not be written")
	}
	st.list = next
	return nil
}

func (st *gameStore) find(name string) (games.Entry, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if i := st.list.Index(games.Normalize(games.Entry{Name: name}).Name); i >= 0 {
		return st.list.Entries[i], true
	}
	return games.Entry{}, false
}

// titleFor is the title communication ID of the saved games that play on this server, or "" when none has one or they
// name different ones (the doctor then cannot tell which game is meant).
func (st *gameStore) titleFor(server, statusURL string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	key, title := servers.Key(servers.Normalize(servers.Entry{Server: server, StatusURL: statusURL})), ""
	for _, e := range st.list.Entries {
		if e.TitleID == "" || games.ServerKey(e) != key {
			continue
		}
		if title != "" && title != e.TitleID {
			return ""
		}
		title = e.TitleID
	}
	return title
}

// uses reports whether any game uses the saved server with this key.
func (st *gameStore) uses(key string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, e := range st.list.Entries {
		if games.ServerKey(e) == key {
			return true
		}
	}
	return false
}

// repoint moves the games that use the saved server oldKey to the server pair of to, after an Edit changed that pair.
// It does nothing when no game uses oldKey or games.json is unreadable (that file is then left as it is).
func (st *gameStore) repoint(oldKey string, to servers.Entry) error {
	if !st.uses(oldKey) {
		return nil
	}
	return st.edit(func(l *games.List) error {
		for i, e := range l.Entries {
			if games.ServerKey(e) != oldKey {
				continue
			}
			e.Server, e.StatusURL = to.Server, to.StatusURL
			e = games.Normalize(e)
			if err := games.Validate(e); err != nil {
				return err
			}
			l.Entries[i] = e
		}
		return nil
	})
}

type gameRef struct {
	Name string `json:"name"`
}

// gameForm is the Add game and Edit game form. It is decoded on its own rather than as a games.Entry, so a request can
// never set a program confirmation. It is the only request that sets a program, its arguments or AllowShared: links, join
// panels and server imports have no field for them. Replace names the game an edit replaces; empty adds a new one.
type gameForm struct {
	Name        string   `json:"name"`
	Server      string   `json:"server"`
	StatusURL   string   `json:"status_url"`
	PlayerName  string   `json:"player_name"`
	TitleID     string   `json:"title_id"`
	Program     string   `json:"program"`
	Args        []string `json:"args"`
	AllowShared bool     `json:"allow_shared"`
	Replace     string   `json:"replace"`
}

// checkProgram checks a program path on this computer before it is saved or started and resolves its links.
var checkProgram = games.CheckLocalProgram

func (s *Server) gameAction(w http.ResponseWriter, r *http.Request) error {
	if err := s.role(false); err != nil {
		return err
	}
	switch r.URL.Path {
	case "/api/games/add":
		var q gameForm
		if err := decode(r, &q); err != nil {
			return err
		}
		e := games.Normalize(games.Entry{Name: q.Name, Server: q.Server, StatusURL: q.StatusURL, PlayerName: q.PlayerName, TitleID: q.TitleID, Program: q.Program, Args: q.Args, AllowShared: q.AllowShared})
		if _, ok := s.servers.find(games.ServerKey(e)); !ok {
			return errors.New("Choose one of your saved servers for this game")
		}
		if e.Program != "" {
			// The path must name a program file on this computer now; it is checked again at every Play. Links in it are
			// resolved, and the resolved path is what is saved, shown, checked, stamped and started.
			real, _, err := checkProgram(e.Program, e.AllowShared)
			if err != nil {
				return errors.New(sentence(err.Error()))
			}
			e.Program = real
		} else if len(e.Args) > 0 {
			return errors.New("Arguments need a program; set the program or clear the arguments")
		} else if e.AllowShared {
			return errors.New("\"" + games.AllowSharedOption + "\" needs a program; set the program or turn the option off")
		}
		if q.Replace != "" {
			return s.games.edit(func(l *games.List) error { return l.Replace(q.Replace, e) })
		}
		return s.games.edit(func(l *games.List) error { return l.Add(e) })
	case "/api/games/remove":
		var q gameRef
		if err := decode(r, &q); err != nil {
			return err
		}
		return s.games.edit(func(l *games.List) error {
			if !l.Remove(q.Name) {
				return errors.New("That game is not in the list")
			}
			return nil
		})
	case "/api/games/use":
		var q gameRef
		if err := decode(r, &q); err != nil {
			return err
		}
		g, ok := s.games.find(q.Name)
		if !ok {
			return errors.New("That game is not in the list")
		}
		e, ok := s.servers.find(games.ServerKey(g))
		if !ok {
			return errors.New("That game's server is no longer in your saved servers; add it again or remove the game")
		}
		return s.useServerAs(e, g.PlayerName)
	}
	return errors.New("Unknown app action")
}

// playRequest is a press of Play: the saved game, by name, and everything the page showed about what Play would start.
// Link is true for Play in the join-link panel, whose server, title and room come from the link. Confirm is the token of
// a confirmation the player just gave, empty before one is asked for. LaunchKey is the games.LaunchKey the page was shown,
// so an edit of the program or its arguments since then (in another tab, say) refuses Play.
type playRequest struct {
	Name      string `json:"name"`
	Program   string `json:"program"`
	LaunchKey string `json:"launch_key"`
	Server    string `json:"server"`
	Title     string `json:"title"`
	Room      string `json:"room"`
	Link      bool   `json:"link"`
	Confirm   string `json:"confirm"`
}

// playConfirm asks the page to show the full program path and its arguments and ask once before Play starts them.
// AllowShared is the saved game's option: the page then says that other users could change what the program runs.
type playConfirm struct {
	Confirm     string   `json:"confirm"`
	Program     string   `json:"program"`
	Args        []string `json:"args"` // shown one per line, as entered
	AllowShared bool     `json:"allow_shared"`
}

// errStale is Play refused because what the page showed is no longer what Play would start.
var errStale = errors.New("What Play would start has changed since this page showed it; check the game, its program, its arguments, whether it allows a program others can change, the server and the title, then press Play again")

// errLinkStale is Play from a join link's panel refused because the app has since opened a newer join link, or none.
var errLinkStale = errors.New("This join link is no longer the newest one the app opened; open the newest join link and press Play in its panel")

// playValues works out what Play passes to the game and refuses anything that differs from what the page showed. Without
// a link it is the game's own saved server and title ID, and no room. With a link it is the current join preselection,
// whose server must be one the player saved and whose title must be the game's.
func (s *Server) playValues(q playRequest, g games.Entry) (launch.Values, error) {
	if !q.Link {
		if q.Server != g.Server || q.Title != g.TitleID || q.Room != "" {
			return launch.Values{}, errStale
		}
		if _, ok := s.servers.find(games.ServerKey(g)); !ok {
			return launch.Values{}, errors.New("That game's server is no longer in your saved servers; add it again or edit the game")
		}
		return launch.Values{Server: g.Server, Title: g.TitleID}, nil
	}
	s.mu.Lock()
	p := s.preselect
	s.mu.Unlock()
	if p == nil || p.Server != q.Server || p.Title != q.Title || p.Room != q.Room {
		return launch.Values{}, errLinkStale
	}
	if g.TitleID != p.Title {
		return launch.Values{}, errors.New("That game is not saved with the link's title ID")
	}
	if !s.servers.hasAddress(p.Server) {
		return launch.Values{}, errors.New("Add the link's server to your saved servers first; Play uses a link's server only once you saved it")
	}
	return launch.Values{Server: p.Server, Title: p.Title, Room: p.Room}, nil
}

// playGame handles a press of Play. It writes its own answer: the state after a start, or a request to confirm the program.
func (s *Server) playGame(w http.ResponseWriter, r *http.Request) error {
	if err := s.role(false); err != nil {
		return err
	}
	var q playRequest
	if err := decode(r, &q); err != nil {
		return err
	}
	g, ok := s.games.find(q.Name)
	if !ok {
		return errors.New("That game is not in the list")
	}
	if g.Program == "" {
		return errors.New("That game has no program to start; edit it to set one, or press Use for the line to give the game")
	}
	if q.Program != g.Program || q.LaunchKey != games.LaunchKey(g) {
		return errStale
	}
	values, err := s.playValues(q, g)
	if err != nil {
		return err
	}
	env, err := launch.Env(os.Environ(), values)
	if err != nil {
		return errors.New(sentence(err.Error()))
	}
	real, fi, err := checkProgram(g.Program, g.AllowShared)
	if err != nil {
		return errors.New(sentence(err.Error()))
	}
	// The saved path was resolved when it was saved. If it has since become a link, Play refuses rather than start what the
	// panel does not show.
	if real != g.Program {
		return errors.New(sentence(g.Program + " now leads to " + real + "; edit the game and save its program again"))
	}
	stamp, err := games.StampOf(g, real, fi)
	if err != nil {
		return errors.New(sentence(err.Error()))
	}
	if !g.ConfirmedFor(stamp) {
		if q.Confirm != stamp.Token() {
			writeJSON(w, playConfirm{Confirm: stamp.Token(), Program: real, Args: append([]string{}, g.Args...), AllowShared: g.AllowShared})
			return nil
		}
		err := s.games.edit(func(l *games.List) error {
			i := l.Index(g.Name)
			if i < 0 || games.LaunchKey(l.Entries[i]) != games.LaunchKey(g) {
				return errStale
			}
			l.Entries[i].Confirmed = &stamp
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := s.start(launch.Command{Program: real, Args: g.Args, Env: env}); err != nil {
		return errors.New(sentence(err.Error()))
	}
	s.games.remember(g.TitleID, g.Name)
	writeJSON(w, s.state())
	return nil
}
