package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/undecuple/re-psn/app/internal/games"
)

func gameState(t *testing.T, f fixture) GameList {
	t.Helper()
	var st State
	if err := json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &st); err != nil {
		t.Fatal(err)
	}
	return st.Games
}

func addGame(t *testing.T, f fixture, name, server, statusURL, player string, want int) {
	t.Helper()
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": name, "server": server, "status_url": statusURL, "player_name": player}, want)
}

func TestGameListAddRemoveAndPersist(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Friends", "Play.Example.org:36100", "", 200)
	if l := gameState(t, f); len(l.Entries) != 0 || l.Error != "" || l.Max != games.MaxEntries {
		t.Fatalf("a new app must start with no games: %+v", l)
	}
	addGame(t, f, "Game <b>one</b>", "play.example.org:36100", "", "Abc_1", 200)
	addGame(t, f, "Game one", "other.example.org:1", "", "", 400)           // not a saved server
	addGame(t, f, "Game <b>one</b>", "play.example.org:36100", "", "", 400) // same name
	addGame(t, f, "", "play.example.org:36100", "", "", 400)
	addGame(t, f, "Two", "play.example.org:36100", "", "no spaces allowed", 400)
	l := gameState(t, f)
	if len(l.Entries) != 1 || l.Entries[0].Name != "Game <b>one</b>" || l.Entries[0].ServerName != "Friends" || l.Entries[0].PlayerName != "Abc_1" {
		t.Fatalf("wrong list: %+v", l.Entries)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(games.PathFor(f.server.opts.ConfigPath)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("games.json: %v %v; want mode 0600", st, err)
		}
	}
	if again := newGameStore(f.server.opts.ConfigPath).view(f.server.servers); len(again.Entries) != 1 {
		t.Errorf("not persisted: %+v", again.Entries)
	}
	callUI(t, f, f.token, "/api/games/remove", map[string]string{"name": "Game <b>one</b>"}, 200)
	callUI(t, f, f.token, "/api/games/remove", map[string]string{"name": "Game <b>one</b>"}, 400)
}

func TestGameListTitleID(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Friends", "play.example.org:36100", "", 200)
	body := map[string]string{"name": "Game", "server": "play.example.org:36100"}
	for _, invalid := range []string{"NPWR00001_000", "NPWR\u202e0001", "NPWR 0001", "<b>x</b>"} {
		body["title_id"] = invalid
		callUI(t, f, f.token, "/api/games/add", body, 400)
	}
	callUI(t, f, f.token, "/api/games/add", map[string]string{"name": "Plain", "server": "play.example.org:36100"}, 200)
	path := games.PathFor(f.server.opts.ConfigPath)
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), `"version": 1`) {
		t.Fatalf("a list without title IDs is not version 1: %s %v", b, err)
	}
	callUI(t, f, f.token, "/api/games/remove", map[string]string{"name": "Plain"}, 200)
	body["title_id"] = " NPWR00001_00 "
	callUI(t, f, f.token, "/api/games/add", body, 200)
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), `"version": 2`) {
		t.Fatalf("a list with a title ID is not version 2: %s %v", b, err)
	}
	for _, list := range []GameList{gameState(t, f), newGameStore(f.server.opts.ConfigPath).view(f.server.servers)} {
		if len(list.Entries) != 1 || list.Entries[0].TitleID != "NPWR00001_00" {
			t.Fatalf("wrong game list: %+v", list)
		}
	}
}

func TestGameListNeedsTokenAndPlayRole(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "S", "h:1", "", 200)
	saveRole(t, f, "host", nil)
	addGame(t, f, "G", "h:1", "", "", 403)
	saveRole(t, f, "play", nil)
	callUI(t, f, "not-the-token", "/api/games/add", map[string]string{"name": "G", "server": "h:1"}, 401)
	if l := gameState(t, f); len(l.Entries) != 0 {
		t.Errorf("a refused request changed the list: %+v", l.Entries)
	}
}

func TestGameUseSetsServerAndNameAndKeepsNameWhenEmpty(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", map[string]any{"name": "Original1", "server": "old.example.org:1"})
	addServer(t, f, "New", "new.example.org:1", "https://new.example.org/status", 200)
	addGame(t, f, "Named", "new.example.org:1", "https://new.example.org/status", "Gamer_9", 200)
	addGame(t, f, "Unnamed", "new.example.org:1", "https://new.example.org/status", "", 200)
	callUI(t, f, f.token, "/api/games/use", map[string]string{"name": "Named"}, 200)
	if v := f.server.file.Settings; v.Server != "new.example.org:1" || v.StatusURL != "https://new.example.org/status" || v.Name != "Gamer_9" {
		t.Errorf("Use Named: %+v", v)
	}
	callUI(t, f, f.token, "/api/games/use", map[string]string{"name": "Unnamed"}, 200)
	if v := f.server.file.Settings; v.Name != "Gamer_9" {
		t.Errorf("a game with no name must leave the saved name alone: %q", v.Name)
	}
	if b, err := os.ReadFile(f.server.opts.ConfigPath); err != nil || !strings.Contains(string(b), "Gamer_9") {
		t.Errorf("settings file: %v %q", err, b)
	}
	callUI(t, f, f.token, "/api/games/use", map[string]string{"name": "Nope"}, 400)
}

func TestGameWithRemovedServerCannotBeUsed(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "S", "gone.example.org:1", "", 200)
	addGame(t, f, "G", "gone.example.org:1", "", "", 200)
	callUI(t, f, f.token, "/api/servers/remove", map[string]string{"server": "gone.example.org:1"}, 200)
	if l := gameState(t, f); len(l.Entries) != 1 || l.Entries[0].ServerName != "" {
		t.Fatalf("a game must stay listed with no server name: %+v", l.Entries)
	}
	callUI(t, f, f.token, "/api/games/use", map[string]string{"name": "G"}, 400)
}

func TestCorruptGameFileIsKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const junk = `{"version": 1, "games": [ nope`
	path := filepath.Join(dir, games.FileName)
	if err := os.WriteFile(path, []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newGameStore(filepath.Join(dir, "re-psn.ini"))
	if v := st.view(newServerStore(filepath.Join(dir, "re-psn.ini"))); v.Error == "" || len(v.Entries) != 0 {
		t.Fatalf("a corrupt file must show an error and no entries: %+v", v)
	}
	if err := st.edit(func(l *games.List) error { return l.Add(games.Entry{Name: "x", Server: "h:1"}) }); err == nil {
		t.Error("a corrupt file was edited")
	}
	if b, _ := os.ReadFile(path); string(b) != junk {
		t.Errorf("the corrupt file was changed: %q", b)
	}
}

// A saved server may hold characters a shell treats as syntax (it can come from an imported list); no game can use it.
func TestGameRefusesAServerThatIsNotPlain(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", nil)
	addServer(t, f, "Odd", "a;touch x:1", "", 200)
	addGame(t, f, "G", "a;touch x:1", "", "", 400)
	if l := gameState(t, f); len(l.Entries) != 0 {
		t.Errorf("a game was added for a server that is not plain: %+v", l.Entries)
	}
}

func TestServerEditMovesItsGames(t *testing.T) {
	f := serveUI(t)
	saveRole(t, f, "play", map[string]any{"name": "Original1", "server": "old.example.org:1"})
	addServer(t, f, "A", "play.example.org:36100", "https://play.example.org/status", 200)
	addServer(t, f, "B", "other.example.org:1", "", 200)
	addGame(t, f, "Uses A", "play.example.org:36100", "https://play.example.org/status", "", 200)
	addGame(t, f, "Uses B", "other.example.org:1", "", "", 200)
	edit := func(server, statusURL string, want int) []byte {
		t.Helper()
		return callUI(t, f, f.token, "/api/servers/add", map[string]any{
			"replace": serverRef{Server: "play.example.org:36100", StatusURL: "https://play.example.org/status"},
			"name":    "A", "server": server, "status_url": statusURL,
		}, want)
	}
	// A game's server must stay plain, so this edit is refused and changes nothing.
	if b := edit("a;b.example.org:1", "https://play.example.org/status", 400); !strings.Contains(string(b), "A game uses this server") {
		t.Errorf("want the game named as the reason, got %s", b)
	}
	if rows := serverState(t, f).Entries; rows[0].Server != "play.example.org:36100" {
		t.Fatalf("a refused edit changed the list: %+v", rows)
	}
	edit("Play.Example.org:36100", "https://play.example.org/new-status", 200)
	l := gameState(t, f)
	if len(l.Entries) != 2 || l.Entries[0].StatusURL != "https://play.example.org/new-status" || l.Entries[0].Server != "play.example.org:36100" || l.Entries[0].ServerName != "A" {
		t.Fatalf("the game did not follow the edit: %+v", l.Entries)
	}
	if l.Entries[1].Server != "other.example.org:1" || l.Entries[1].ServerName != "B" {
		t.Fatalf("another server's game changed: %+v", l.Entries[1])
	}
	if again := newGameStore(f.server.opts.ConfigPath).view(f.server.servers); again.Entries[0].StatusURL != "https://play.example.org/new-status" {
		t.Errorf("not persisted: %+v", again.Entries)
	}
	callUI(t, f, f.token, "/api/games/use", map[string]string{"name": "Uses A"}, 200)
	if v := f.server.file.Settings; v.Server != "play.example.org:36100" || v.StatusURL != "https://play.example.org/new-status" {
		t.Errorf("Use after the edit: %+v", v)
	}
}
