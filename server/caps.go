package main

import "time"

// GET_CAPS asks which features the server offers this player; CAPS answers. It exists so a title that needs only some
// features can see, before it relies on one, whether the server has it. The reply is the request id, a bit set and the
// server version:
//
//	GET_CAPS  req u32                                  (after HELLO)
//	CAPS      req u32 | bits u32 | version blob
//
// A client ignores bits it does not know, and treats a bit as "not offered" when it is clear. A server that predates
// GET_CAPS answers the request with ERROR bad request (1).
const (
	msgGetCaps = 0x04
	msgCaps    = 0x94

	capRooms     = 1 << 0 // create, search, join and leave rooms
	capScores    = 1 << 1 // record and read scores
	capRoomCodes = 1 << 2 // invite-only rooms and join by code
	capPeerKeys  = 1 << 3 // PEER_AUTH and PEER_KEY pushes
	capProbe     = 1 << 4 // the UDP probe: the server answers a PROBE from this player's P2P socket
	capRelay     = 1 << 5 // relay streams and relay datagrams for this player
	capDiscover  = 1 << 6 // the server answers LAN discovery (-discover)
	capPassRelay = 1 << 7 // the relay needs a pass (AUTH) for this player; capRelay is clear until one with scope relay is accepted. Also the only bit GET_CAPS shows before AUTH under -require-pass connect
	capCompatKey = 1 << 8 // SET_COMPAT_KEY: rooms match only players with the same compatibility key (compat.go)
)

// capsFor is the bit set for c's title. The probe depends on -no-peer-titles and a peer rule, the relay also on
// -relay and a relay rule (peerRelayOff: one read of the rules for both); the rest are always on. Holds s.mu.
func (s *Server) capsFor(c *client) uint32 {
	bits := uint32(capRooms | capScores | capRoomCodes | capPeerKeys | capCompatKey)
	peerOff, relayOff := s.peerRelayOff(c.commID)
	if !peerOff {
		bits |= capProbe
		if s.relay && !relayOff {
			if s.requireRelayPass {
				bits |= capPassRelay
			}
			if !s.requireRelayPass || c.passAllows(scopeRelay, time.Now()) {
				bits |= capRelay
			}
		}
	}
	if s.discover {
		bits |= capDiscover
	}
	return bits
}

// preAuthCaps is all GET_CAPS shows a connection that has said HELLO but not yet signed in under -require-pass connect:
// the pass bit, as capsFor would set it, and nothing else. The caller holds s.mu.
func (s *Server) preAuthCaps(c *client) uint32 {
	if s.relay && s.requireRelayPass && !s.relayOff(c.pendComm) {
		return capPassRelay
	}
	return 0
}

func (s *Server) getCaps(c *client, req uint32) (byte, []byte) {
	w := &writer{}
	w.u32(req)
	w.u32(s.capsFor(c))
	w.blob([]byte(version))
	return msgCaps, w.b
}
