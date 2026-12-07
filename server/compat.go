package main

// Compatibility keys (docs/protocol.md, 7.5). Players of one title can run different builds and mod sets, and a room
// that mixes them desyncs. A title that cares computes a short opaque key (for example a hash of its build id and its
// sorted mod list) and sends it once per connection with SET_COMPAT_KEY, after HELLO and before its first room request:
//
//	SET_COMPAT_KEY  req u32 | key blob   (1 to 64 bytes, each 0x21 to 0x7E)   -> OK
//
// From then on the rooms it creates carry the key, SEARCH_ROOMS lists only rooms with the same key, and a join into a
// room with another key is refused with errIncompatible. A player that never sends a key has the empty key: it sees and
// joins only rooms without one, so an old client keeps working and never meets a keyed room. The server compares the
// bytes and gives them no other meaning. GET_CAPS bit capCompatKey says the server knows the request; a server from
// before it answers ERROR 1 (unknown type).
const (
	msgSetCompatKey = 0x06
	errIncompatible = 11 // JOIN_ROOM, JOIN_BY_CODE: the room's compatibility key differs from the player's
	maxCompatKey    = 64
)

// validCompatKey reports whether k is 1 to maxCompatKey bytes of printable ASCII without the space.
func validCompatKey(k []byte) bool {
	if len(k) == 0 || len(k) > maxCompatKey {
		return false
	}
	for _, b := range k {
		if b < 0x21 || b > 0x7E {
			return false
		}
	}
	return true
}

// setCompatKey handles SET_COMPAT_KEY. The key is set once per connection: sending the same key again is OK and
// changes nothing; a different key, or a first key while the player is already in a room, is ERROR 1. Holds s.mu.
func (s *Server) setCompatKey(c *client, req uint32, rd *reader) (byte, []byte) {
	raw := rd.blob()
	if rd.err != nil || !validCompatKey(raw) {
		return msgError, errReply(req, errBadRequest)
	}
	key := string(raw)
	switch {
	case key == c.compatKey:
	case c.compatKey != "":
		s.refused(c, "set compat key", "key already set")
		return msgError, errReply(req, errBadRequest)
	case len(c.rooms) > 0:
		s.refused(c, "set compat key", "already in a room")
		return msgError, errReply(req, errBadRequest)
	}
	c.compatKey = key
	return msgOK, okReply(req)
}

// compatShort is the key as the status page shows it: its first 8 bytes.
func compatShort(k string) string {
	if len(k) > 8 {
		return k[:8]
	}
	return k
}
