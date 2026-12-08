package main

// Display tags. The status page, /api/stats and /api/rooms show a short tag after the name of each room member who has
// not signed in, and a mark instead for one who has (leaderboards show names only), so that a reader can tell such
// players apart from each other and from signed-in players. A tag is 4 lowercase hex characters drawn from crypto/rand when the connection becomes a player. It
// lives and dies with the connection: a reconnect gets a new one. It is never derived from the address, never logged and
// never sent to a game: the protocol, and so the name a game sees, is unchanged. A tag is not an identity: 16 bits repeat,
// and anyone can reconnect for another.
//
// A name is up to 16 bytes the server does not check, so a name could carry its own mark, tag or list separator, a
// lookalike of one, or a bidi or zero-width character that reorders or hides its neighbours. A list of banned characters
// cannot keep up with Unicode, so every view shows a player's name through one allow list, the characters of a PSN online
// ID (displayName here; the same rule in status.js, the app's Go views and its app.js): ASCII letters, digits, "-" and "_"
// are kept and every other character, and every byte that is not valid UTF-8, shows as "?". The rule is for display only:
// the JSON keeps the name as sent, and the server accepts the same names as before.

import (
	crand "crypto/rand"
	"encoding/hex"
	"io"
	"strings"
	"time"
)

// displayTagLen is the tag's length in hex characters.
const displayTagLen = 4

// newDisplayTag draws a tag from src, crypto/rand when src is nil. A failed read gives no tag rather than a weak one.
func newDisplayTag(src io.Reader) string {
	if src == nil {
		src = crand.Reader
	}
	var b [displayTagLen / 2]byte
	if _, err := io.ReadFull(src, b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// signedIn reports whether c holds an accepted pass that still counts: it has not run out (the mark lasts until expiry
// plus passSkew, 60 s), and its signing key was not taken out of the key file. Outside -require-pass connect the player
// then shows its tag again; under connect mode the connection is closed at that point instead (and on a revoked account
// in either mode). A reload that removes the key clears the pass's scopes but keeps the connection, and an accepted pass
// always has at least one scope. The caller holds s.mu.
func signedIn(c *client, now time.Time) bool {
	return c.sub != "" && c.passScopes != 0 && now.Unix()-passSkew < c.passExp
}

// displayName is a player's name as every status view shows it: each ASCII letter, digit, "-" and "_" (the characters of
// a PSN online ID) is kept, and every other character, and each byte that is not valid UTF-8, becomes one "?". Nothing is
// removed or cut, so the name keeps its length in characters. Display only.
func displayName(name string) string {
	var b strings.Builder
	for _, r := range name { // an invalid byte comes out as utf8.RuneError, one byte at a time
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// memberTag is what the status views show for c: the tag and false, or "" and true for a signed-in player, whose mark
// replaces the tag. The caller holds s.mu.
func memberTag(c *client, now time.Time) (string, bool) {
	if signedIn(c, now) {
		return "", true
	}
	return c.tag, false
}
