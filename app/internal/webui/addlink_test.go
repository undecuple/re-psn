package webui

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/undecuple/re-psn/app/internal/addlink"
	"github.com/undecuple/re-psn/app/internal/appinstance"
)

// openReply exchanges a launch nonce and returns the add-server offer the page would get, or nil.
func openReply(t *testing.T, f fixture, nonce string) *addlink.Offer {
	t.Helper()
	var reply struct {
		Token string         `json:"token"`
		Add   *addlink.Offer `json:"add"`
	}
	if err := json.Unmarshal(callUI(t, f, nonce, "/api/open", struct{}{}, 200), &reply); err != nil || reply.Token != f.token {
		t.Fatal("launch exchange", err)
	}
	return reply.Add
}

func reopenNonce(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(u.Fragment, "token=")
}

func TestAddLinkReachesOnlyThePageThatOpensItsLaunchLink(t *testing.T) {
	f := serveUI(t)
	offer, err := addlink.Parse("re-psn://add?server=play.example.org&port=36101&name=Friends")
	if err != nil {
		t.Fatal(err)
	}
	if f.server.OfferAdd(addlink.Offer{Server: "play.example.org:036101"}) == nil {
		t.Fatal("an offer Parse never returns was accepted")
	}
	if err := f.server.OfferAdd(offer); err != nil {
		t.Fatal(err)
	}
	if got := openReply(t, f, f.nonce); got == nil || *got != offer {
		t.Fatalf("first launch offer %+v", got)
	}
	// Nothing was saved: the list is unchanged until the person presses Add server.
	var state State
	if json.Unmarshal(callUI(t, f, f.token, "/api/state", nil, 200), &state) != nil || len(state.Servers.Entries) != 0 || state.Settings.Server != "" {
		t.Fatal("an add-server link changed saved state")
	}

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

	// A second launch with a link forwards it through the authenticated reopen; its new launch link carries it once.
	other, _ := addlink.Parse("re-psn://add?server=%5B2001:db8::1%5D")
	link, err := peer.ReopenWith(ctx, profile, binary, other.Link())
	if err != nil {
		t.Fatal("reopen with link", err)
	}
	nonce := reopenNonce(t, link)
	if got := openReply(t, f, nonce); got == nil || *got != other {
		t.Fatalf("forwarded offer %+v", got)
	}
	callUI(t, f, nonce, "/api/open", struct{}{}, 401)

	// A plain reopen after it carries no offer, and an unused offer does not survive a newer launch link.
	if _, err = peer.ReopenWith(ctx, profile, binary, offer.Link()); err != nil {
		t.Fatal(err)
	}
	link, err = peer.Reopen(ctx, profile, binary)
	if err != nil {
		t.Fatal(err)
	}
	if got := openReply(t, f, reopenNonce(t, link)); got != nil {
		t.Fatalf("plain reopen carried offer %+v", got)
	}

	// The reopen route refuses a link without the key's proof over it, and a link that is not in its canonical form.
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
	good := offer.Link()
	for _, c := range []struct {
		body map[string]string
		want int
	}{
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge), "add": good}, 401},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(strings.Repeat("0", 64), "request", challenge+"\n"+good), "add": good}, 401},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge+"\n"+good), "add": good + "&name=x"}, 401},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge+"\nre-psn://join?server=play.example.org"), "add": "re-psn://join?server=play.example.org"}, 400},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge+"\nre-psn://add?server=Play.example.org"), "add": "re-psn://add?server=Play.example.org"}, 400},
		{map[string]string{"challenge": challenge, "proof": appinstance.Proof(key, "request", challenge+"\n"+good), "add": good}, 200},
	} {
		if got := post(c.body); got != c.want {
			t.Fatalf("reopen add %q status%d want%d", c.body["add"], got, c.want)
		}
	}
	if _, err := peer.ReopenWith(ctx, profile, binary, "re-psn://add?server=a\nb"); err == nil {
		t.Fatal("a link with a line break was sent")
	}
}

// openRefused exchanges a launch nonce and reports whether the page is told a link was refused, and any offer.
func openRefused(t *testing.T, f fixture, nonce string) (bool, *addlink.Offer) {
	t.Helper()
	var reply struct {
		Token       string         `json:"token"`
		Add         *addlink.Offer `json:"add"`
		LinkRefused bool           `json:"link_refused"`
	}
	if err := json.Unmarshal(callUI(t, f, nonce, "/api/open", struct{}{}, 200), &reply); err != nil || reply.Token != f.token {
		t.Fatal("launch exchange", err)
	}
	return reply.LinkRefused, reply.Add
}

// A refused link opens the app with a fixed note instead of nothing: the page is told only that a link was refused,
// never the link, and the note goes with one launch link, as an offer does.
func TestRefusedLinkOpensTheAppWithANote(t *testing.T) {
	f := serveUI(t)
	offer, _ := addlink.Parse("re-psn://add?server=play.example.org")
	f.server.OfferAdd(offer)
	f.server.OfferRefused() // the later call wins: a refused note replaces an offer
	if refused, add := openRefused(t, f, f.nonce); !refused || add != nil {
		t.Fatalf("refused %v offer %+v", refused, add)
	}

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

	// From a second launch, through the authenticated reopen.
	link, err := peer.ReopenWith(ctx, profile, binary, appinstance.RefusedLink)
	if err != nil {
		t.Fatal("reopen with the refused note", err)
	}
	if refused, add := openRefused(t, f, reopenNonce(t, link)); !refused || add != nil {
		t.Fatalf("forwarded: refused %v offer %+v", refused, add)
	}
	// A plain reopen after it carries no note, and an offer clears an earlier note.
	if link, err = peer.Reopen(ctx, profile, binary); err != nil {
		t.Fatal(err)
	}
	if refused, _ := openRefused(t, f, reopenNonce(t, link)); refused {
		t.Fatal("plain reopen carried the refused note")
	}
	if _, err = peer.ReopenWith(ctx, profile, binary, appinstance.RefusedLink); err != nil {
		t.Fatal(err)
	}
	if link, err = peer.ReopenWith(ctx, profile, binary, offer.Link()); err != nil {
		t.Fatal(err)
	}
	if refused, add := openRefused(t, f, reopenNonce(t, link)); refused || add == nil || *add != offer {
		t.Fatalf("offer after note: refused %v offer %+v", refused, add)
	}
}
