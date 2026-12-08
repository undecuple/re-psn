package webui

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/addlink"
	"github.com/undecuple/re-psn/app/internal/appinstance"
)

// openJoinReply exchanges a launch nonce and returns the add and join offers the page would get.
func openJoinReply(t *testing.T, f fixture, nonce string) (*addlink.Offer, *addlink.Join) {
	t.Helper()
	var reply struct {
		Token string         `json:"token"`
		Add   *addlink.Offer `json:"add"`
		Join  *addlink.Join  `json:"join"`
	}
	if err := json.Unmarshal(callUI(t, f, nonce, "/api/open", struct{}{}, 200), &reply); err != nil || reply.Token != f.token {
		t.Fatal("launch exchange", err)
	}
	return reply.Add, reply.Join
}

// A join link only preselects: the page gets it once, and no file, setting or saved list changes, and the named game
// server is not contacted, until the person presses a button.
func TestJoinLinkReachesThePageAndSavesOrContactsNothing(t *testing.T) {
	f := serveUI(t)
	game, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer game.Close()
	port := game.Addr().(*net.TCPAddr).Port
	join, err := addlink.ParseJoin("re-psn://join?server=127.0.0.1:" + strconv.Itoa(port) + "&title=npwr00860_00&room=42")
	if err != nil {
		t.Fatal(err)
	}
	if f.server.OfferJoin(addlink.Join{Server: join.Server, Title: "npwr00860_00", Room: "42"}) == nil {
		t.Fatal("a join request ParseJoin never returns was accepted")
	}
	if f.server.OfferJoin(addlink.Join{Server: join.Server, Title: join.Title, Room: "042"}) == nil {
		t.Fatal("a room ID with a leading zero was accepted")
	}
	// An add offer set first is replaced: a launch link carries one link at most.
	add, _ := addlink.Parse("re-psn://add?server=play.example.org")
	if err := f.server.OfferAdd(add); err != nil {
		t.Fatal(err)
	}
	if err := f.server.OfferJoin(join); err != nil {
		t.Fatal(err)
	}
	gotAdd, gotJoin := openJoinReply(t, f, f.nonce)
	if gotAdd != nil || gotJoin == nil || *gotJoin != join {
		t.Fatalf("launch offers add %+v join %+v", gotAdd, gotJoin)
	}
	callUI(t, f, f.nonce, "/api/open", struct{}{}, 401)

	var state State
	if json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &state) != nil {
		t.Fatal("state")
	}
	if len(state.Servers.Entries) != 0 || len(state.Games.Entries) != 0 || state.Settings.Server != "" || state.Play.Status != "unchecked" {
		t.Fatalf("a join link changed state: servers %d games %d target %q play %q", len(state.Servers.Entries), len(state.Games.Entries), state.Settings.Server, state.Play.Status)
	}
	for _, name := range []string{"re-psn.ini", "servers.json", "games.json"} {
		if _, err := os.Stat(filepath.Join(f.dir, name)); !os.IsNotExist(err) {
			t.Fatalf("a join link wrote %s", name)
		}
	}
	// Nothing dialled the game server: a connection made while handling the link would be waiting to be accepted.
	if err := game.(*net.TCPListener).SetDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if c, err := game.Accept(); err == nil {
		c.Close()
		t.Fatal("the join link's server was contacted before any button was pressed")
	} else if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatal(err)
	}
}

func TestJoinLinkPassesThroughTheAuthenticatedReopen(t *testing.T) {
	f := serveUI(t)
	openJoinReply(t, f, f.nonce) // use up the first launch link
	owner, yes, err := appinstance.Acquire(filepath.Join(f.dir, "re-psn.ini"))
	if err != nil || !yes {
		t.Fatal("instance lock", err)
	}
	defer owner.Close()
	if err := owner.Publish(f.server.Locator()); err != nil {
		t.Fatal(err)
	}
	peer, yes, err := appinstance.Acquire(filepath.Join(f.dir, "re-psn.ini"))
	if err != nil || yes {
		t.Fatal("second instance became owner", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	profile, binary := filepath.Join(f.dir, "profile"), filepath.Join(f.dir, "missing-server")

	join, _ := addlink.ParseJoin("re-psn://join?server=%5B2001:db8::1%5D:36101&title=SYNTHETIC&room=7")
	link, err := peer.ReopenWith(ctx, profile, binary, join.Link())
	if err != nil {
		t.Fatal("reopen with join link", err)
	}
	nonce := reopenNonce(t, link)
	if gotAdd, gotJoin := openJoinReply(t, f, nonce); gotAdd != nil || gotJoin == nil || *gotJoin != join {
		t.Fatalf("forwarded add %+v join %+v", gotAdd, gotJoin)
	}
	callUI(t, f, nonce, "/api/open", struct{}{}, 401)

	// A later add link replaces an unused join link, and a plain reopen carries neither.
	if _, err := peer.ReopenWith(ctx, profile, binary, join.Link()); err != nil {
		t.Fatal(err)
	}
	add, _ := addlink.Parse("re-psn://add?server=play.example.org")
	if link, err = peer.ReopenWith(ctx, profile, binary, add.Link()); err != nil {
		t.Fatal(err)
	}
	if gotAdd, gotJoin := openJoinReply(t, f, reopenNonce(t, link)); gotAdd == nil || gotJoin != nil {
		t.Fatalf("add after join: add %+v join %+v", gotAdd, gotJoin)
	}
	if link, err = peer.Reopen(ctx, profile, binary); err != nil {
		t.Fatal(err)
	}
	if gotAdd, gotJoin := openJoinReply(t, f, reopenNonce(t, link)); gotAdd != nil || gotJoin != nil {
		t.Fatalf("plain reopen carried add %+v join %+v", gotAdd, gotJoin)
	}

	// The reopen route refuses a join link without the key's proof over it, one not in canonical form, a join link sent as
	// an add link, and two links at once.
	key := f.server.Locator().Key
	post := func(body map[string]string) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", f.origin+"/api/reopen", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	var nonceBytes [32]byte
	rand.Read(nonceBytes[:])
	challenge := hex.EncodeToString(nonceBytes[:])
	good, other := join.Link(), add.Link()
	sign := func(s string) string { return appinstance.Proof(key, "request", challenge+"\n"+s) }
	loose := "re-psn://join?server=play.example.org&title=t&room=7"
	for _, c := range []struct {
		body map[string]string
		want int
	}{
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge), "join": good}, 401},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(strings.Repeat("0", 64), "request", challenge+"\n"+good), "join": good}, 401},
		{map[string]string{"challenge": challenge, "proof": sign(good), "join": good + "&room=8"}, 401},
		{map[string]string{"challenge": challenge, "proof": sign(good + other), "join": good, "add": other}, 401},
		{map[string]string{"challenge": challenge, "proof": sign(other + good), "join": good, "add": other}, 401},
		{map[string]string{"challenge": challenge, "proof": sign(loose), "join": loose}, 400},
		{map[string]string{"challenge": challenge, "proof": sign(good), "add": good}, 400},
		{map[string]string{"challenge": challenge, "proof": sign(other), "join": other}, 400},
		{map[string]string{"challenge": challenge, "proof": sign(good), "join": good}, 200},
	} {
		if got := post(c.body); got != c.want {
			t.Fatalf("reopen %q status%d want%d", c.body, got, c.want)
		}
	}
	if _, err := peer.ReopenWith(ctx, profile, binary, "re-psn://join?server=a\nb"); err == nil {
		t.Fatal("a link with a line break was sent")
	}
	if _, err := peer.ReopenWith(ctx, profile, binary, "re-psn://launch?x=1"); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("a link that is neither add nor join was sent", err)
	}
}

// A refused join link reaches the page only as the refused flag: no join request, no add offer, no link text. The flag,
// an add offer and a join request replace each other, the last one set winning.
func TestRefusedJoinLinkGivesOnlyTheFlag(t *testing.T) {
	f := serveUI(t)
	join, _ := addlink.ParseJoin("re-psn://join?server=play.example.org&title=T&room=1")
	if err := f.server.OfferJoin(join); err != nil {
		t.Fatal(err)
	}
	f.server.OfferRefused()
	body := callUI(t, f, f.nonce, "/api/open", struct{}{}, 200)
	var reply map[string]any
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	if reply["link_refused"] != true || reply["join"] != nil || reply["add"] != nil || len(reply) != 2 || strings.Contains(string(body), "re-psn") {
		t.Fatalf("refused reply %s", body)
	}

	owner, yes, err := appinstance.Acquire(filepath.Join(f.dir, "re-psn.ini"))
	if err != nil || !yes {
		t.Fatal("instance lock", err)
	}
	defer owner.Close()
	if err := owner.Publish(f.server.Locator()); err != nil {
		t.Fatal(err)
	}
	peer, _, err := appinstance.Acquire(filepath.Join(f.dir, "re-psn.ini"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	profile, binary := filepath.Join(f.dir, "profile"), filepath.Join(f.dir, "missing-server")
	// A join link, then the refused note from a later launch: the note wins and the join request is gone.
	if _, err := peer.ReopenWith(ctx, profile, binary, join.Link()); err != nil {
		t.Fatal(err)
	}
	link, err := peer.ReopenWith(ctx, profile, binary, appinstance.RefusedLink)
	if err != nil {
		t.Fatal(err)
	}
	body = callUI(t, f, reopenNonce(t, link), "/api/open", struct{}{}, 200)
	reply = nil
	if err := json.Unmarshal(body, &reply); err != nil || reply["link_refused"] != true || reply["join"] != nil || len(reply) != 2 {
		t.Fatalf("refused after join %s", body)
	}
	// And the other way round: a join link after the refused note clears the flag.
	if _, err := peer.ReopenWith(ctx, profile, binary, appinstance.RefusedLink); err != nil {
		t.Fatal(err)
	}
	if link, err = peer.ReopenWith(ctx, profile, binary, join.Link()); err != nil {
		t.Fatal(err)
	}
	body = callUI(t, f, reopenNonce(t, link), "/api/open", struct{}{}, 200)
	reply = nil
	if err := json.Unmarshal(body, &reply); err != nil || reply["link_refused"] != nil || reply["join"] == nil {
		t.Fatalf("join after refused %s", body)
	}
}
