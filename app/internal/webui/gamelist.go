package webui

import (
	"errors"
	"net/http"
	"sync"

	"github.com/undecuple/re-psn/app/internal/games"
	"github.com/undecuple/re-psn/app/internal/servers"
)

// GameRow is one saved game as the page sees it. ServerName is the saved server's name, empty when that server has since
// been removed from the saved list: such a game cannot be used until another server is chosen for it.
type GameRow struct {
	games.Entry
	ServerName string `json:"server_name"`
}

// GameList is the games part of the app state. Error is set when games.json is unreadable: the list is then empty and
// read-only, and the file is left as it is.
type GameList struct {
	Entries []GameRow `json:"entries"`
	Error   string    `json:"error"`
	Max     int       `json:"max"`
}

// gameStore holds the list. Its mutex is separate from Server.mu so a slow save never blocks the state snapshot.
type gameStore struct {
	mu   sync.Mutex
	path string
	list *games.List
	err  error
}

func newGameStore(configPath string) *gameStore {
	st := &gameStore{path: games.PathFor(configPath)}
	st.list, st.err = games.Load(st.path)
	if st.list == nil {
		st.list = &games.List{}
	}
	return st
}

// view lists the games with the names of their saved servers, looked up in saved.
func (st *gameStore) view(saved *serverStore) GameList {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := GameList{Entries: []GameRow{}, Max: games.MaxEntries}
	if st.err != nil {
		out.Error = "Games could not be read; the file was left unchanged"
		return out
	}
	for _, e := range st.list.Entries {
		row := GameRow{Entry: e}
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

func (s *Server) gameAction(w http.ResponseWriter, r *http.Request) error {
	if err := s.role(false); err != nil {
		return err
	}
	switch r.URL.Path {
	case "/api/games/add":
		var q games.Entry
		if err := decode(r, &q); err != nil {
			return err
		}
		if _, ok := s.servers.find(games.ServerKey(games.Normalize(q))); !ok {
			return errors.New("Choose one of your saved servers for this game")
		}
		return s.games.edit(func(l *games.List) error { return l.Add(q) })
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
