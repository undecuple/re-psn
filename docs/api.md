# Protocol

Game clients talk to the server over one TCP connection (default port 36100).
The server is in `server/`, the C client is in `client/psnr.h`, and both are
tested against each other (`server/client_test.go`, `server/client_auth_test.go`).

[protocol.md](protocol.md) is the reference for the same protocol: exact byte layouts, the order of checks and the error code
each request can return. This page explains and advises.

The desktop's [profile/trophy/social framework](app-framework-api.md) has its own versioned local broker and HTTPS
contracts. Its identities do not authenticate sessions on the game protocol described here.

## Contents

- [Framing](#framing)
- [Session](#session)
- [Sign-in passes](#sign-in-passes)
- [Rooms](#rooms)
- [Peer keys](#peer-keys)
- [Leaderboards](#leaderboards)
- [UDP](#udp)
- [Relay](#relay)
- [Real-time titles such as rollback](#real-time-titles-such-as-rollback)
- [HTTP](#http)

## Framing

Every integer is big-endian.

```text
u8 type | u16 length | payload (length bytes)
```

- **Requests** (client → server) and **replies** (server → client) start their
  payload with `u32 req`. The client picks the id and the reply echoes it, so
  several requests can be in flight at once. NP's Matching2 and Score APIs are
  asynchronous, and titles do have more than one request outstanding.
- **Pushes** (types `0xA0`–`0xAF`) are server-initiated events. They have no
  request id.
- A request whose payload is under 4 bytes has no `req` to echo: the server drops it with no reply and leaves the connection open.

Room replies and pushes for each control connection are queued in the order
the server applies the corresponding room operations, including disconnects.
A delayed reply to one player therefore preserves the order of ownership
changes sent to the remaining players. Ordering applies separately to each
connection. A slow connection that exceeds the server's
[outbound limits](running.md#slow-clients-and-event-delivery) is closed;
the client must reconnect and obtain current room state.

Field notation used below:

- `blob`: a `u16` length followed by that many bytes.
- `[n]`: a fixed-width field, NUL-padded.
- `member`: a room member entry.

`member` is 29 bytes followed by a `blob`:

```text
member_id u16 | user_id u32 | online_id [16] | ip [4] | p2p_port u16 | owner u8 | data blob
```

`ip` and `p2p_port` are where the player receiving the entry should send
that member's P2P traffic, so two players can be given different addresses for
the same member:
- **From another network** (a different public address), once the member's
  P2P socket has sent a UDP PROBE (below): the public address and port the
  probe came from, which is its router's mapping.
- **From the same network** (the same public address): the member's LAN
  address from its probe and the port it sent in HELLO. Most routers can't
  loop traffic back in to their own public address.
- **Without a probe:** the address the server sees the member's TCP
  connection come from, and the port it sent in HELLO.

`data` is the member's own data (Matching2 member bin attributes), set when it
creates or joins the room. Game traffic goes between peers directly; the
server carries it only with `-relay` (see [Relay](#relay)).

## Session

| Type | Name | Request (after `req`) | Reply |
|---|---|---|---|
| 0x01 | HELLO | `comm_id [12]` `online_id [16]` `p2p_port u16` | HELLO_ACK |
| 0x02 | HEARTBEAT | optional `rtt_ms u16` | none (ERROR 7 before HELLO) |
| 0x03 | PEER_AUTH | none | OK |
| 0x04 | GET_CAPS | none, or `want u32` (bit 0: send me NOTICE pushes; from 0.14.0) | CAPS (after 0.5.0; a server from 0.5.0 or before answers ERROR 1) |
| 0x05 | AUTH | `version u8` (1) `pass blob` (at most 2048 bytes) | OK, or ERROR 10; ERROR 1 from a server with no pass settings (and from one before this) |
| 0x06 | SET_COMPAT_KEY | `key blob` (1 to 64 bytes, 0x21 to 0x7E) | OK, or ERROR 1; a server from 0.12.0 or before answers ERROR 1. See [Compatibility keys](#compatibility-keys) |

**HEARTBEAT `rtt_ms`:** a client may add the round trip it last measured to the server, in milliseconds (`u16`, big endian;
`0xFFFF` means unknown). The server keeps the latest value, shows it on the status page and in `/api/stats` (`rtt_ms`, parallel to
`members`, `null` when there is none, it is unknown, or it is older than 3 minutes), and uses it for nothing else. It is reported
by the player, not measured by the server, and nobody checks it. A value above 60000 clears the report. Bytes after the first two
are ignored. A HEARTBEAT without the field changes nothing: clients that do not send it keep working, and a server from before
this field ignores the body of a HEARTBEAT, so a client that sends it works against older servers too. The C client times each request it
sends until its reply is read (send to reply, so the server's own time is included), reports the smallest of the last eight from
the last 60 seconds (0xFFFF when none is that recent) in the HEARTBEAT that `psnr_poll` sends, once a title opts in with `psnr_report_rtt(c, 1)`, which is recommended; the default is off. See `client/psnr.h`. The desktop app's
Go client (`app/internal/client`) does the same: it times each call, and `Conn.ReportRTT(true)` makes `Heartbeat` carry the smallest of the
last eight; the default is off.

**HELLO fields:**
- `comm_id` is the title's NP communication ID (`NPWR00001_00`), 1 to 12
  bytes. It scopes rooms and leaderboards: two titles never see each other's.
  The server checks only that it is not empty.
- `online_id` is the player's name, up to 16 bytes; the server checks no
  character set. For a name a player chooses, use 3 to 16 of `A-Za-z0-9_-`,
  starting with a letter. One player per name on a server,
  compared case-insensitively: a HELLO with a name another connection holds
  gets ERROR 8. From the same IP address it is taken to be the same player
  reconnecting (a title that crashed and restarted), so the server closes the
  old connection and accepts the new one.
- `p2p_port` is the UDP port the title receives peer traffic on, or 0.

HELLO must come first. Any other request before it gets ERROR 7. A connection sends HELLO once; a second HELLO on the same connection gets ERROR 1 and changes nothing. Under `-require-pass connect` HELLO reserves no name and makes no token until AUTH is accepted (see [Connect mode](#connect-mode)).

**Limits:** every blob a client puts in a room (CREATE_ROOM, JOIN_ROOM, SET_ROOM_DATA,
ROOM_MESSAGE) is at most 4096 bytes, else error 1. Game files do not go over the wire.
The server refuses connections beyond `-max-conns` (default 4096) in total, and beyond `-max-conns-per-addr` (default 32) from one
address (an IPv6 address counts as its /64) and closes a connection that sends more than `-max-req-rate` (default 200)
requests in a second.

**Timeout:** a connection that sends nothing for 90 seconds is dropped. The C
client's `psnr_poll` sends a HEARTBEAT every 20 seconds.

**Replies:**

| Type | Name | Payload (after `req`) |
|---|---|---|
| 0x81 | HELLO_ACK | `user_id u32` `public_ip [4]` `token u32` (the token UDP PROBEs carry; 0.3 on) `flags u8` (bit 0: the server relays; 0.3 on. Clear for a title in `-no-peer-titles`, after 0.5.0, or with a `-title-rules` entry with `peer` or `relay` false, after 0.10.0. bit 1: invite-only rooms, see below; 0.4 on. bit 2: the server issues peer keys, see "Peer keys"; after 0.4. bit 3: a pass is needed to connect, `-require-pass connect`, and `token` is 0 until AUTH; a hint only, see [Connect mode](#connect-mode)) |
| 0x94 | CAPS | `bits u32` `version blob`: which features the server offers this player (bits below), and the server version text |
| 0x93 | OK | — (to AUTH under `-require-pass connect`: `token u32`, the UDP token; read it only if 4 more bytes are there) |
| 0x8F | ERROR | `code u32` |

**Capabilities (GET_CAPS, after 0.5.0).** A title that needs only some features can ask, after HELLO, what the server offers it before it relies on one. The reply's `bits` are:

| Bit | Name | Set when |
|---|---|---|
| 0 | rooms | always: create, search, join and leave rooms |
| 1 | scores | always: record and read scores |
| 2 | room codes | always: invite-only rooms and join by code |
| 3 | peer keys | always: PEER_AUTH and PEER_KEY pushes |
| 4 | probe | the server answers a UDP PROBE from this player's P2P socket; clear for a title in `-no-peer-titles` or with a `-title-rules` entry with `peer` false |
| 5 | relay | the server relays streams and datagrams for this player: `-relay` is on, the title is not in `-no-peer-titles` and its `-title-rules` entry sets neither `peer` nor `relay` false |
| 6 | discover | the server answers LAN discovery (`-discover`) |
| 7 | pass for relay | `-relay` and `-require-pass relay` are on, the title is not in `-no-peer-titles` and its `-title-rules` entry sets neither `peer` nor `relay` false (before AUTH under `-require-pass connect` this is the only bit GET_CAPS shows, and its version text is empty): the relay needs a pass (see [Sign-in passes](#sign-in-passes)); bit 5 stays clear until one with the `relay` scope is accepted |
| 8 | compatibility keys | always, from 0.13.0: SET_COMPAT_KEY is understood and rooms match only players with the same key (see [Compatibility keys](#compatibility-keys)) |
| 9 | notice | always, from 0.14.0: the server sends NOTICE pushes to a client that asks (see "Notices" below) |

A clear bit means the server does not offer the feature to this player. Ignore bits you do not know: later versions may add them. GET_CAPS before HELLO gets ERROR 7 (no hello). A server that predates GET_CAPS answers it with ERROR 1 (bad request); treat that as "nothing reported". The relay bit matches HELLO_ACK's bit 0, except under `-require-pass relay`, where it stays clear until a pass with the `relay` scope is accepted.

**Notices (from 0.14.0).** The operator can send every player a short text, such as "Server restarting in 5 minutes for
an update", and the server sends "Server stopping" on a clean stop just before it closes the connection. Only a client that
asks gets one: it sends GET_CAPS with a 4-byte `want` field after `req` and bit 0 set. Without the field nothing changes, a
later GET_CAPS with the bit clear turns notices off, and a server from 0.13.0 or before ignores the field, so asking is safe
everywhere. The push is NOTICE (0xA9): `seconds u32` (how long until the server expects to stop, 0 when not given) and
`text blob` (1 to 200 bytes of UTF-8, printable characters only, no line breaks or other control characters). The server
keeps the latest notice until its stop time (10 minutes when it has none) and sends it again, with the seconds left, to a
client that asks later, just before the CAPS reply (under `-require-pass connect`, a client that asks before AUTH gets
it just before the OK to its AUTH). Show the text as text only: the server checks it, but a forged server
or anyone on the path can send anything. The C client has `PSNR_WANT_NOTICE`, `PSNR_NOTICE` and `psnr_notice_parse`; the
desktop app's Go client has `Conn.Caps(ctx, client.WantNotice)`, the `*Notice` push and `Conn.LastNotice`, and the app shows
the notice from its last check as a banner on the Play page when that check used a game connection: a check that
reads a working status URL opens none, so it sees no notice. Operators send one through the [admin API](admin-api.md#notices).
[protocol.md](protocol.md#66-notice-0xa9) has the exact rules.

**Error codes:**

| Code | Meaning |
|---|---|
| 1 | bad request (malformed, or a value out of range) |
| 2 | not found |
| 3 | room full |
| 4 | not the room owner |
| 5 | not in that room, or no such room: every room request that names a room id, except JOIN_ROOM, answers 5 for an unknown room; JOIN_ROOM answers 2; JOIN_BY_CODE answers 2 for an unknown code |
| 6 | limit reached: the server's room limit, or the player is already in `-max-player-rooms` rooms; for CREATE_ROOM, the title's `max_rooms` or `max_player_rooms`, or a `max` above its `max_room_size`, in the operator's `-title-rules` file; for JOIN_ROOM or JOIN_BY_CODE, the title's `max_player_rooms`; for a score request, the server's score store failed or a title, board or player limit was reached (see [Leaderboards](#leaderboards)); for JOIN_ROOM, JOIN_BY_CODE or SET_ROOM_DATA, the room's state would not fit one ROOM_JOINED reply (see Rooms) |
| 7 | no HELLO yet |
| 8 | name taken (HELLO; under `-require-pass connect`, AUTH): another player on this server has it |
| 9 | no relay (STREAM_*): the server runs without `-relay`, or the relay is off for either player's title (`-no-peer-titles`, or a `-title-rules` entry with `peer` or `relay` false) |
| 10 | pass refused (AUTH), or a pass is needed (STREAM_*): the pass is malformed, expired, for another server, signed by an unknown key, revoked or not allowed here; nothing changed. Under `-require-pass connect`, also any request but HELLO, AUTH, HEARTBEAT and GET_CAPS before AUTH is accepted (see [Connect mode](#connect-mode)) |
| 11 | incompatible (JOIN_ROOM, JOIN_BY_CODE, from 0.13.0): the room's compatibility key is not the player's, so the room needs a different version or mods (see [Compatibility keys](#compatibility-keys)) |

## Sign-in passes

Optional and off by default (`-pass-key-file`, see [running.md](running.md)). A host can require that a player holds a pass from a
login service the host trusts before the relay carries anything for them. The server never contacts a provider and holds no
provider secret: it checks an Ed25519 signature offline against public keys from a file. A pass shows that a GitHub or Discord
account signed in. It says nothing about who the player is or what name they use; `online_id` is still unauthenticated.

**AUTH (0x05)** is sent after HELLO: `version u8` (1; 2 is reserved for a pass bound to a client key and is refused today) and
`pass blob`, at most 2048 bytes. The reply is OK or ERROR 10. A refused AUTH changes nothing, and a connection is closed after 3 refused AUTH requests in a row (a good one starts the count again; the reply to the third is not guaranteed to arrive before the close); bytes after the pass also refuse it. A second AUTH on the same
connection is a refresh: it must name the same account and replaces the first pass's scopes and expiry. A server with no pass
settings answers ERROR 1, as a server from before AUTH does. A client must not treat ERROR 1, or capability bit 7, as proof of
anything: both can be forged on a plain TCP connection. Whether to send a pass, and to which server, is the player's own
setting.

**The pass** is `v1.` + base64url(payload) + `.` + base64url(signature), with no padding. The signature is Ed25519 over the ASCII
bytes `v1.` + base64url(payload) exactly as sent; nothing is canonicalised and there is no algorithm field. The payload is
compact JSON with exactly these fields; an unknown or missing one refuses the pass, and so does a `cnf` field (a bearer-only
server will not ignore a key binding):

| Field | Rule |
|---|---|
| `v` | `"v1"` |
| `kid` | names a key in the key file; a pass for a kid that is not listed is refused |
| `iss` | equals `-pass-issuer` |
| `aud` | equals `-pass-audience`, which must not be empty |
| `sub` | `github:<number>` or `discord:<number>` (1 to 19 digits, no leading zero); no name or email |
| `scope` | an array of `"connect"` and `"relay"`, no repeats; `connect` is needed for `-require-pass connect` and ignored otherwise |
| `iat`, `exp` | whole seconds; `exp` after `iat` and at most 3600 s later; both compared with 60 s of skew |

**What it opens.** With `-require-pass relay`, a stream or a relayed datagram between two players needs a pass with the `relay`
scope at both ends that has not run out (see below); otherwise STREAM_CONNECT and STREAM_ACCEPT get ERROR 10 and the datagram is dropped and
counted as `relay_no_pass`. AUTH accepts a pass whose `iat` is up to 60 s ahead of the server's clock, and `exp` may be 3600 s after `iat`. The pass lapses 60 s after `exp` (the skew AUTH allows) without the connection closing, so a pass can open the relay for up to 3719 s, about 62 minutes, from when it was accepted. The pass is checked when a stream or datagram starts, and a stream that is open ends when the pass of either player lapses (60 s after `exp`, unless that player's own connection sends a refresh AUTH; a closed connection cannot extend it), when the key that signed it leaves the key file, or when its account is revoked; it may still end earlier on its own or by idling out (`-relay-idle`). Rooms, scores and direct peer traffic need no
pass. `-pass-max-conns-per-sub` limits how many connections one account can hold. `-pass-revoked-file` lists accounts to refuse; on
SIGHUP the server reads it again and closes their live connections and open relay streams. A key taken out of the key file ends the passes it signed at the same SIGHUP, and the relay streams they cover: their holders lose the relay until they sign in again.

**What a client can rely on.** Only GET_CAPS bit 5 says whether this player can use the relay. HELLO_ACK flag bit 0 and the relay hint in ROUTE still describe the server, not the pass, so a player without a pass who follows them gets ERROR 10. A refused connection count (`-pass-max-conns-per-sub`) also answers ERROR 10; an old connection that has gone quiet counts until the server notices it is gone.

### The pass format, exactly

This is the whole format, so that a login service, or any other program, can make or check a pass without reading the server's
code. [`server/testdata/pass_vectors.jsonl`](../server/testdata/pass_vectors.jsonl) holds worked examples (see below).

- **Text.** A pass is ASCII of at most 2048 bytes in all, counting `v1.` and both dots; a longer one is refused before anything is
  decoded. It has three parts, each followed by one `.` except the last: the letters `v1`, the payload, the signature. No space,
  line break or other character is allowed anywhere in it.
- **base64url, no padding.** The payload and the signature use the alphabet of RFC 4648 section 5 (`A-Z a-z 0-9 - _`) without `=`.
  The unused bits of the last character must be zero, so every byte string has one spelling. `+`, `/` and `=` are refused.
- **Signature.** 64 bytes, Ed25519 (RFC 8032), over the ASCII bytes of `v1.` followed by the payload part exactly as it appears in
  the pass. It is not made over the decoded payload, and nothing is canonicalised.
- **Payload.** One JSON object (RFC 8259) in UTF-8, with no byte order mark and nothing after it but whitespace. A login service
  writes it compact. It has the eight names in the table above (`v`, `kid`, `iss`, `aud`, `sub`, `scope`, `iat`, `exp`), all
  lowercase and each once, in any order. The server also reads a ninth name, `cnf`, which is only ever refused: a pass that has it,
  with any value, even `null`, is refused. Any other name, a missing field, or a value of another type refuses the pass, and a
  strict checker also refuses `null` where a string, number or list belongs (the next section says what this server does with it). `iat` and `exp` are JSON
  integers written in decimal, with no fraction and no exponent: `1800000000.0` and `1.8e9` are refused although their value is
  whole. `iat` is from 0 to 2^40, `exp` is after `iat` and at most 3600 later, and a number that does not fit 64 bits is refused.
  `scope` holds one or two strings from `connect` and `relay`, no repeat, in either order. Every string is compared exactly: no case folding, no trimming.
- **Time.** At the moment of checking, `iat` is at most 60 s ahead of the clock and `exp` is more than 60 s behind it. A pass is
  therefore good from 60 s before its `iat` to 59 s after its `exp`.

**What the Go server does today.** It reads the payload with Go's `encoding/json`, which is more lenient than the list above in three
ways, and this server does not tighten them:

- **Key names are matched without regard to case.** `"AUD"`, `"auD"` and `"Sub"` are taken for `aud` and `sub`.
- **A repeated key is not an error, and the last one wins.** `"aud":"other","aud":"mine"` is read as `mine`, and `exp` given twice
  is the second. The same holds across spellings that differ only in case: the last of `"aud"` and `"AUD"` wins.
- **A `null` is read as a missing value, and a missing `iat` is read as 0.** `"sub":null` is an empty subject and `"exp":null` is
  an `exp` of 0, so each is refused by the check that follows (`subject`, `lifetime`, and so on). `iat` is the one field this lets through: `"iat":null`,
  or no `iat` at all, is an `iat` of 0, and with an `exp` of 3600 or less the pass is accepted until 60 s after that `exp`.
  A login service must always write all eight fields with real values, and a strict checker refuses a `null` and a missing `iat`.

Everything else above is enforced as written; a `null` for any other field is refused, as is a missing one. A key that is not one of the eight even when case is ignored refuses the pass. Only
your own login service signs passes, so a payload like this can exist only if that service wrote it; a login service must never
write a repeated key or a key with capitals. A program that checks passes without being this server should refuse all of these. Two readers that disagree about a
repeated key can disagree about a pass, which is why the file marks these payloads for strict checkers.

**Test vectors.** `server/testdata/pass_vectors.jsonl` has one JSON object per line. The first line is `meta`: the key id, the public key,
the issuer and the audience a verifier is set up with, and a statement that the key is a throwaway made for tests (its seed is the
SHA-256 of a public sentence, so anyone can make it again, and no server or login service may trust it). Each other line is one
input, `pass` checked at `now` (Unix seconds), with `accept` (what the Go server does) and, for a refusal, the server's `reason`
text. Where `strict` is `false`, the Go server accepts a pass that a strict checker must refuse; there are seven such lines. The
file has valid passes, bad signatures, a wrong issuer or audience, an unknown key id, both ends of the 60 s skew, lifetimes, whole and fractional numbers, `null` and missing fields, unknown fields, `cnf`,
repeated keys, case variants, padded and standard-alphabet encodings, every `scope` form, and 2048 and 2049 byte passes. `TestPassVectors` runs
every line against the server's check; `TestPassVectorsFileIsCurrent` checks that the file matches the generator in `server/pass_vectors_gen_test.go`,
whose comment says how to rewrite it after a change.

### Connect mode

`-require-pass connect` (comma-separate it with `relay` to require both) makes AUTH the way in. A connection is not a player
until a pass with the `connect` scope is accepted. Off by default; a server without it behaves as described above.

- **Before AUTH.** HELLO is read but only parked: it reserves no name, makes no token (HELLO_ACK carries `token` 0 and flag bit 3),
  and the connection is in no player list, room, UDP lookup or relay lookup. A PROBE or RELAY datagram with its id is dropped as
  `unauthorized`. The only requests answered are AUTH, HEARTBEAT (no reply, as usual) and GET_CAPS, which shows only bit 7 when
  the relay needs a pass. Every other request, defined or not, gets ERROR 10, and a second HELLO gets ERROR 1. A request before
  HELLO still gets ERROR 7, AUTH included.
- **AUTH accepted.** The server registers the player as HELLO does without this mode: the name check (ERROR 8 if another address
  holds the name; the same address takes over its old connection), the account limit, and the UDP `token`. OK carries that
  `token u32`; a refresh returns the same one. The pass is verified before anything is changed, and a refused AUTH changes nothing.
  A refused name counts like a refused pass toward the 3 refusals that close the connection.
- **Names.** Only a signed-in connection holds a name, so a connection that never signs in cannot keep anyone out of theirs. A
  name is still not authenticated: it proves nothing about who the player is.
- **Time.** A connection must sign in within 30 seconds of being accepted. The time is counted from accept, not from HELLO, and
  HEARTBEAT does not extend it. Before AUTH a frame may declare at most 2055 payload bytes (a 2048-byte pass and its framing); a
  longer header closes the connection before the body is read. After AUTH the usual limits apply.
- **Limits.** `-pass-max-unauth-conns` (default 64) and `-pass-max-unauth-per-addr` (default 4) cap the connections that have not
  signed in; one over the limit is closed at accept with no reply. They also count against `-max-conns` and
  `-max-conns-per-addr`. A relay stream connection counts until its first frame arrives.
- **Refresh.** A second AUTH is the one allowed repeat: same account, and the pass must carry the `connect` scope too, so a
  refresh cannot drop it. The connection is closed 60 s after the current pass's `exp` unless a refresh moved that time, so a
  client refreshes before then. A key taken out of the key file closes its holders' connections at SIGHUP.
- **Old clients.** A client that does not send AUTH is refused on purpose: its first request after HELLO gets ERROR 10 and it is
  closed at the deadline. HELLO_ACK flag bit 3 and the token are hints for clients, not authority; a forged server can say
  anything.
- **Open relay streams.** A relay stream ends with the passes of its two players. With `-require-pass relay` or `connect` it ends 60 s
  after the earlier `exp` unless that player's own connection sends a refresh AUTH, and at SIGHUP when the key that signed either pass was removed;
  in every mode it ends at SIGHUP when either account is revoked.
- **Not covered.** Passes bound to a client key (version 2) and the login service are not built.

### Sending a pass from a client

The C client has `psnr_auth(c, pass, len, timeout_ms)` and the desktop app's Go client has `Conn.Auth(ctx, pass)`. Both send AUTH with
version 1 and the pass exactly as given, 1 to 2048 bytes, and refuse an empty or longer pass before anything is sent (the C client also refuses a timeout of 0 or less). Neither
fetches, stores, parses or checks a pass, and neither prints or logs it; the title or host program holds the pass and decides
whether to send it and to which server. The result is OK, or the ERROR code: 10 (pass refused or needed), 8 (name taken, in connect
mode) or 1 (a server with no pass settings, or from before AUTH: not proof of anything, see above). Under `-require-pass connect` the
OK carries the UDP token and the client uses it from then on; without those four bytes it keeps the HELLO token. A second call is the
refresh, and a client makes it before the current pass's `exp`. HELLO_ACK flag bit 3 (`psnr_pass_hint`, `HelloAck.PassRequired`) and
GET_CAPS bit 7 (`PSNR_CAP_PASS_RELAY`) tell a client whether to expect a pass; they are hints only. The Go client sends GET_CAPS with `Conn.Caps`.

**Limits, plainly.** A pass is a bearer token sent over the game's plain TCP: anyone who can read the connection can use it until
it expires, so it lives at most about an hour (62 minutes with the clock skew, see above). It proves an account signed in; it does not prove anything about the player and holds no
secret worth stealing. The server logs a short keyed hash of the account (the key is random, made at each start and never stored, so the tag cannot be reversed by guessing account numbers and changes after a restart), never a pass, and the status page and `/api/stats` never show an
account. The login service that signs passes is not part of this server.

## Rooms

These are modelled on sceNpMatching2 rooms.

- A room belongs to the creator's title.
- Member ids count up from 1 in join order.
- The creator is the owner. If the owner leaves, ownership passes to the
  longest-standing member.
- The room closes when the last member leaves or disconnects.

| Type | Name | Request (after `req`) | Reply |
|---|---|---|---|
| 0x10 | CREATE_ROOM | `max u8` `flags u32` `external blob` `internal blob` `member_data blob` | ROOM_JOINED |
| 0x11 | SEARCH_ROOMS | `start u16` `max u16` | ROOM_LIST |
| 0x12 | JOIN_ROOM | `room_id u64` `member_data blob` | ROOM_JOINED |
| 0x13 | LEAVE_ROOM | `room_id u64` | OK |
| 0x14 | SET_ROOM_DATA | `room_id u64` `which u8` `data blob` | OK |
| 0x15 | ROOM_MESSAGE | `room_id u64` `to u16` `data blob` | OK |
| 0x16 | KICK_MEMBER | `room_id u64` `member_id u16` | OK |
| 0x17 | SET_ROOM_ACCESS | `room_id u64` `mode u8` (0 public, 1 invite-only) | ROOM_ACCESS |
| 0x18 | JOIN_BY_CODE | `code [8]` `member_data blob` | ROOM_JOINED |
| 0x19 | GET_ROOM_ACCESS | `room_id u64` | ROOM_ACCESS |

**Details:**
- **Room data:** `external` is shown to searchers. `internal` is shown only to
  members.
- **SET_ROOM_DATA:** only the owner may call it. `which` selects the field:
  0 = external, 1 = internal, 2 = flags (`data` is a 4-byte u32). Flags are
  opaque to the server and shown to searchers in ROOM_LIST, so a title can
  mark its room closed.
- **ROOM_MESSAGE:** `to` is a member id, or 0 for every member except the
  sender. A `to` that is not in the room, or is the sender, gets OK and delivers nothing.
- **KICK_MEMBER:** only the owner may call it.
- **SEARCH_ROOMS:** lists rooms of the caller's title that are not full,
  oldest first. `start` is a 0-based offset into that list.
- **Invite-only rooms (0.4 on):** the owner calls SET_ROOM_ACCESS with mode 1; the room gets an 8-character code, is left out of
  SEARCH_ROOMS and the status page, and cannot be joined by room ID (error 2) except by a member who is already in it. Mode 0 lists it
  again and the code stops working; the code also ends with the room. The code uses the symbols
  `0123456789ABCDEFGHJKMNPQRSTVWXYZ` (40 bits from `crypto/rand`, no I, L, O or U) and is sent as 8 bytes; the server reads it
  case-insensitively and takes `O` as 0 and `I` or `L` as 1. Any member may read it with GET_ROOM_ACCESS, so anyone in the room can
  invite. JOIN_BY_CODE answers a wrong, expired or other-title code with error 2 and a malformed one with error 1; either counts as a
  miss on the connection and on its address (an IPv6 /64 counts as one address), and 5 misses on one connection or 20 on one address in 60
  seconds close the connection. The code is never logged or shown on the status page.
- **JOIN_ROOM** on a room the caller is already in returns the room again
  instead of an error.
- **Compatibility keys:** see [below](#compatibility-keys). A player that sent one finds and joins only rooms with the same
  key; a player that did not finds and joins only rooms without one.
- **Reply size:** a ROOM_JOINED reply must fit one packet of 65535 bytes. It is
  26 bytes plus the room's external and internal blobs plus, per member, 31 bytes
  and the member's data. A join (JOIN_ROOM or JOIN_BY_CODE) that would make the
  reply too big is refused with error 6 and the joiner is not added, so the
  other members hear nothing. A member who asks again (JOIN_ROOM) gets error 6
  when the reply has grown too big. With 4096-byte member data a room holds 15
  members; with a full 4096-byte internal blob, fewer. The connection stays open.
  SET_ROOM_DATA (`which` 0 or 1) is held to the same limit: a blob that would
  make the room's own reply too big gets error 6 and the room is unchanged, so a
  member who asks again always gets an answer.

**Replies:**

| Type | Name | Payload (after `req`) |
|---|---|---|
| 0x90 | ROOM_JOINED | `room_id u64` `my_member u16` `owner u16` `max u8` `flags u32` `external blob` `internal blob` `count u8` `member × count` |
| 0x97 | ROOM_ACCESS | `mode u8` `code [8]` (NUL bytes unless mode is 1) |
| 0x91 | ROOM_LIST | `total u16` `count u16`, then `count` × (`room_id u64` `owner online_id [16]` `cur u8` `max u8` `flags u32` `external blob`) |

**Pushes.** These go to every member except the one who acted, unless noted. Two exceptions: a ROOM_MSG with `to` set goes to that member only, and the owner who kicks a member is told by MEMBER_LEFT, like the rest.

| Type | Name | Payload |
|---|---|---|
| 0xA1 | MEMBER_JOINED | `room_id u64` `member` |
| 0xA2 | MEMBER_LEFT | `room_id u64` `member_id u16` `owner u16` (the owner after the leave) |
| 0xA3 | ROOM_DATA | `room_id u64` `which u8` `data blob` |
| 0xA4 | ROOM_MSG | `room_id u64` `from u16` `to u16` (0 = everyone) `data blob` |
| 0xA5 | KICKED | `room_id u64`, sent to the kicked member only; the rest get MEMBER_LEFT |
| 0xA6 | STREAM_OFFER | `stream_id u32` `from_user u32` `vport u16`: a relayed stream is waiting for you (see "Relay") |
| 0xA8 | PEER_KEY | `room_id u64` `user u32` `key [16]`: the key you share with that member in that room (see "Peer keys"); sent only to a member who sent PEER_AUTH, about a member who did too |
| 0xA9 | NOTICE | `seconds u32` `text blob`: a short text from the operator (see "Notices" under Session); sent only to a client that asked with GET_CAPS `want` bit 0, from 0.14.0 |
| 0xA7 | ROUTE | `room_id u64` `user u32` `flags u8`: how to reach that member; bit 0 set = streams to it go through the relay (the server sets it for a player whose probe came from an address other than the `local_ip` it sent, and who is on another network, and for every player with `-relay-force`; never, even with `-relay-force`, when either player's title is in `-no-peer-titles` or has a `-title-rules` entry with `peer` or `relay` false). Sent to both sides when a member joins, only with `-relay` |

### Compatibility keys

From 0.13.0. Players of one title can run different builds and mod sets, and joining a room with another build or mod set
desyncs. A title that cares sends a compatibility key once per connection, after HELLO (after AUTH under
`-require-pass connect`) and before its first room request: SET_COMPAT_KEY (0x06), `key blob`, answered OK. The key is
1 to 64 bytes of printable ASCII without the space (0x21 to 0x7E), for example a hex hash of the build id and the sorted
mod ids; [integrating.md](integrating.md#compatibility-keys) says how to build it. The server compares it as bytes.

- CREATE_ROOM: the room takes the creator's key (or none) for its whole life.
- SEARCH_ROOMS: lists only rooms with the caller's key, and `total` counts only those. A player without a key sees only
  rooms without one, so modded and unmodded players never meet.
- JOIN_ROOM and JOIN_BY_CODE: a room with another key, or a keyed room for a player without one and the other way round,
  answers ERROR 11. The game can say "this room needs a different version or mods". A correct room code that meets
  ERROR 11 is not counted as a wrong code.
- The same key again is OK. A different key on the same connection, or a first key while the player is in a room, is
  ERROR 1; so is an empty, over-long or non-printable key.

ROOM_LIST and ROOM_JOINED are unchanged. GET_CAPS bit 8 says the server has keys. A server from 0.12.0 or before answers
SET_COMPAT_KEY with ERROR 1 and does not filter rooms, so a title that relies on the filter checks bit 8 first. A client that
never sends a key keeps working unchanged on both. The key is shown on the status page (its first 8 characters) and as
`compat_key` in `/api/stats` and `/api/rooms`: it is not secret, so it must never carry anything personal. Byte layouts and
examples are in [protocol.md](protocol.md#75-compatibility-keys).

## Peer keys

Game datagrams between players who connect directly never pass through the server, so it cannot vouch for who sent one, as it does for a relayed datagram. A relayed datagram is vouched for by the server only when the title checks that it came from the server's address (see [Relay](#relay)). Peer keys let two players tag their packets to each other and check the tags they get.

- **Asking.** A client sends PEER_AUTH (no body) after HELLO, only if HELLO_ACK's flag bit 2 is set; the reply is OK. Asking twice changes nothing. A client that never asks gets no key and nobody gets a key about it, so older clients and titles are unaffected, and a server from before this does not set the bit.
- **The keys.** When two members who both asked are in a room together (when the second joins, or when the second asks), each gets a PEER_KEY push with the same new random 16-byte key about the other. A third member gets a different key for each of its own pairs. The key is new for every join and is not kept by the server or used for anything else.
- **What it gives.** A key only two players and the server hold, so a member cannot forge a packet from another member to a third, and a sender outside the room cannot make one. What the tags look like on a game's packets is up to the client: the C client and the app's client add helpers for it in later releases.
- **What it does not give.** The keys travel over the plain TCP connection like the HELLO token, so someone who can read a player's network traffic can read them: no confidentiality, and no protection from a path attacker. Direct TCP streams are not covered.
- **Replay.** A key gives no replay protection by itself. The server issues one key per pair of players per join, and the protocol carries no counter, so nothing in the keys or the protocol tells a repeated packet from a new one. Recommendation (not part of the protocol): a title that tags packets with a key should put a sequence number or nonce inside the tagged data and drop any repeat.

## Leaderboards

These are modelled on sceNpScore.

- A board is keyed by (title, `board u32`).
- Each player keeps their best score only.
- Ties go to whoever set the score first.

| Type | Name | Request (after `req`) | Reply |
|---|---|---|---|
| 0x20 | RECORD_SCORE | `board u32` `order u8` `score s64` `comment blob` (≤ 64 bytes) | SCORE_RECORDED |
| 0x21 | GET_RANKING | `board u32` `start u32` `count u16` (≤ 100) | RANKING |
| 0x22 | GET_RANKING_BY_ID | `board u32` `n u16` (≤ 100) `online_id [16] × n` | RANKING |

**Details:**
- **`order`:** 0 = higher is better, 1 = lower is better (lap times); any other value acts as 0. The
  first RECORD_SCORE on a board sets it. On PSN this is server-side board
  config that the title never sends, so the client passes the order it knows
  from the title.
- **GET_RANKING `start`:** a 1-based rank; 0 is ERROR 1. A `start` past the end, or a `count` of 0, gets zero rows, not an error.
- **Names on a board** are matched exactly, capital letters included, although HELLO compares names case-insensitively.
- **GET_RANKING_BY_ID** returns one row per requested id, in request order.
  An id with no score gets rank 0 and score 0.
- **Limits** (memory store): the store keeps boards for at most 1000 titles,
  a title has at most 1000 boards and a board at most 10000 players. A
  RECORD_SCORE that would start a title or a board, or add a player, past
  any of them gets ERROR 6 and is not kept; a player already on a
  full board can still improve their score. The limits are fixed in the
  server, not set by a flag.

**Replies:**

| Type | Name | Payload (after `req`) |
|---|---|---|
| 0xB0 | SCORE_RECORDED | `rank u32`: the player's rank after recording (their best stands if this one is worse) |
| 0xB1 | RANKING | `total u32` `count u16`, then `count` × (`rank u32` `online_id [16]` `score s64` `comment blob` `recorded_unix u64`) |

## UDP

The server also listens on UDP, by default on the same port as TCP (36100; `-tcp-addr` and `-udp-addr` can differ, and DISCOVER_REPLY carries both ports). This is how a
player behind a router gets reachable: the router gives the title's P2P
socket a public port that the server can't see over TCP. Every packet starts
with the four bytes `PSNR` and a type byte.

| Type | Name | From → to | Payload |
|---|---|---|---|
| 0x01 | PROBE | P2P socket → server | `user_id u32` `token u32` `local_ip [4]` |
| 0x81 | PROBE_REPLY | server → P2P socket | `public_ip [4]` `public_port u16` |
| 0x02 | PUNCH | P2P socket → peer | `user_id u32` |
| 0x04 | DISCOVER | client → server (broadcast) | `nonce u32` then zero padding, 64 bytes in all (opt-in, `-discover`) |
| 0x84 | DISCOVER_REPLY | server → client | `nonce u32` `tcp_port u16` `udp_port u16` `flags u8` `players u16` `name [24]` `version [12]` (52 bytes) |

- **PROBE.** Sent from the P2P socket after HELLO, repeated until a
  PROBE_REPLY arrives, and then about every 15 seconds while the title is online, because some home gateways drop an idle
  UDP mapping after 30 seconds (a 2010 measurement study of home gateways, Haetoenen et al., IMC 2010, reported a minimum near 30 seconds and a median
  near 3 minutes; RFC 4787 asks for at least 2 minutes). Send it from the title's own P2P socket. `user_id` and `token` come from HELLO_ACK; a probe with the wrong
  token is ignored, so nobody can move another player's endpoint. The probe
  must also come from the same IP address as the player's TCP connection; one
  from another address gets no PROBE_REPLY and changes nothing (the server's
  `-udp-any-source` turns this off). A player whose UDP leaves from another
  public address than its TCP, such as behind some multi-WAN routers or
  carrier NAT, is refused unless the server sets that flag; its members are
  then given the address TCP shows. `local_ip` is the client's own address,
  given to players on the same network; the server keeps it only if it is
  private, carrier-grade NAT, link-local or the probe's source address.
- **PUNCH.** When a peer appears, a few of these sent to the address its
  member entry gives open this side's router for the peer's traffic. Both
  sides do it.
- **DISCOVER.** Finds servers on the local network; see [Finding a server on the LAN](connecting.md#finding-a-server-on-the-lan).
  The server answers only with `-discover` on, only a datagram of exactly 64 bytes (the four-byte header, `nonce`, then
  zeros), and only to a private, carrier-grade NAT, link-local or loopback source address. The reply goes to the sender and
  echoes `nonce`. `flags` bit 0: the server relays. `players` is the number of connected clients (at most 65535). `name` and
  `version` are ASCII padded with NUL (the name is at most 24 bytes, the version is cut at 12). The reply is never larger
  than the request. With `-discover` off, or for a datagram of any other length, type 0x04 is an unknown type: it is
  dropped without a reply and counted as `malformed`.
- **Receiving.** Anything starting with `PSNR` is a control packet; the
  runtime drops it before the title sees it.

A player whose router picks a new public port for every destination
("symmetric NAT") can't be reached this way. [lab/](../lab/README.md) reproduces all of this in
Docker.

## Relay

For players who can't reach each other directly. The server does this only
with `-relay`: it costs the host's bandwidth. HELLO_ACK's flags say whether it
is on.

**Streams.** A player behind a router can't take an incoming connection. The
server works out who is in that position: a member whose probe came from an address that differs from the `local_ip` the member
sent in its PROBE (a client that sends 0.0.0.0 or nothing usable counts as behind a router), seen from another network. It tells the
other members with a ROUTE push when that member joins, and does not send another: a member that has not probed yet when someone
joins gets a ROUTE without bit 0, and nothing corrects it later. To open a stream to
such a member:

1. Open a new TCP connection to the server and send, as its first message
   (instead of HELLO), STREAM_CONNECT: `req u32` `user_id u32` `token u32`
   `to_user u32` `vport u16`.
2. The target gets a STREAM_OFFER push and opens its own new connection with
   STREAM_ACCEPT: `req u32` `user_id u32` `token u32` `stream_id u32`.
3. The server answers both connections with STREAM_READY (0x96, `req u32`),
   then copies bytes between them until either side closes. From here on
   there is no framing; the connection is the stream.

Both players must share a room. The target has 10 seconds to accept; after
that, and on any other failure, the connecting side gets an ERROR instead of
STREAM_READY.

**Datagrams.** A client that punched a peer but never heard from it directly
sends through the server's UDP port instead:

| Type | From → to | Payload |
|---|---|---|
| 0x03 RELAY | P2P socket → server | `from_user u32` `token u32` `to_user u32` then the datagram |
| 0x03 RELAY | server → P2P socket | `from_user u32` then the datagram |

The sender must use the address of its TCP connection, as for a probe
(unless `-udp-any-source`). The server sends it on from its UDP port to the
target's probed endpoint. The
target's router already lets packets from there in, because the target's
probes go there. Receivers unwrap it and hand the payload to the title as if
it came from that member's address.

A title must check the source address of every 0x03 datagram it reads from
its P2P socket before it trusts `from_user`. Any room member knows every other
member's endpoint and can send a datagram with this header straight to the
title's UDP port, with any `from_user` it likes. The C client's
`psnr_relay_unwrap_from` returns 0 unless the datagram's source IP and port
equal the server's UDP address (`psnr_server_addr`), then unwraps as
`psnr_relay_unwrap` does. `psnr_relay_unwrap` does not check the source: prefer
`psnr_relay_unwrap_from`.

## Real-time titles such as rollback

A title that runs a fixed-rate peer-to-peer session of its own, for example a rollback fighting game sending a small
datagram 30 to 60 times a second, can use the rooms, the endpoints and the relay above without any change to the server.
The server does not know what a rollback session is and enforces nothing about it. What follows is a convention for titles
that want it; no title has used it yet, and the server's behaviour that it relies on is covered by `server/relay_rollback_test.go`.

**One P2P socket.** The protocol has one UDP endpoint per player: the port sent in HELLO. A title that runs its session on
its own UDP socket makes that socket the P2P socket: it sends that port in HELLO, sends the PROBE and the PUNCH packets from
it (`psnr_probe_packet`, `psnr_punch_packet` in the C client), and reads each peer's `ip` and `p2p_port` from the member entries
(ROOM_JOINED and MEMBER_JOINED). It drops anything `psnr_is_control` matches before its own code sees it, so no datagram of the
session may begin with the four bytes `PSNR`. A second UDP socket gets no endpoint of its own; the server keeps one per player.

**Marking and agreeing.** A room that holds a session is marked by the title, in fields the server stores and does not read:

- a reserved bit of the room `flags`, and a record in the `external` blob, such as `rb=1;ver=3`, both set by the owner when
  it creates the room. Searchers see both in ROOM_LIST, so a build that does not match never joins;
- the same record in each member's `data`, which the owner and every other member read from the member entries, so each side
  can refuse a peer whose record differs.

A mismatch is refused by the title: there is no server-side check and no fallback. Only the owner can change the room's flags
and blobs (SET_ROOM_DATA). The record is public to anyone who can search, so it carries no secret.

**Roles.** The room's owner hosts. If the owner leaves, ownership passes (MEMBER_LEFT carries the new owner), and a session
that cannot move its host simply ends. The room's `room_id` is the same for every member and can serve as the session id.
Member ids count up in join order and are not reused within a room, so a player index can follow them.

**Direct, hole-punched or relayed.** Peers send directly to the endpoints they were given; a few PUNCH packets from both sides
open the routers first, and the 15 second PROBE keeps the mapping alive. A player behind a router that picks a new public port per
destination cannot be punched. When two players cannot reach each other and the server runs `-relay` (HELLO_ACK flags bit 0,
GET_CAPS bit 5), a title may send through it with `psnr_relay_wrap` and read with `psnr_relay_unwrap_from`. The client decides:
the server never reroutes a datagram by itself, so a title that must not relay simply never wraps, and one that shows the path to
the player knows which it is using.

**What the relay carries.** Any payload that fits one UDP datagram: the server reads datagrams up to 65536 bytes and adds no
size limit of its own, but an IPv4 UDP datagram holds at most 65507 bytes, and the relay header takes 17 of them, so the most one
relayed datagram carries is 65490 bytes (`PSNR_RELAY_MAX_PAYLOAD` in the C client, whose `psnr_relay_wrap` returns 0 for a longer
payload; the test sends 1, 1200, 1472, 9000 and 60000 bytes whole). Datagrams are not queued, resent or reordered by the server. One source address gets `-max-udp-rate`
packets a second in total, 1000 by default, shared by its probes and relayed datagrams, and players behind one router share it,
so a session of 60 packets a second per player is far inside it. On loopback a relayed datagram of 32 to 100 bytes arrives about
70 microseconds after it was sent (median of three runs, a shared machine); on a real network the delay is the path to the
server plus the path from it, which is longer than the direct path and is not measured here. Relayed traffic costs the host's
bandwidth, as the Relay section says.

**Round trip.** `psnr_rtt_ms` is the round trip to the server, not to a peer, and `psnr_report_rtt` reports it to the server for the
host's status page. It says nothing about the path between two players; a session measures that itself.

## HTTP

This is a separate listener, off unless `-http` names an address (for example
`127.0.0.1:36101`). It is read-only and has no authentication unless `-http-token` is set.

| Path | Returns |
|---|---|
| `/` | status page: rooms and leaderboards, refreshes every 5 s |
| `/api/stats` | the same data as JSON, plus aggregate `udp_drops` counters; see [UDP guardrails](udp-guardrails.md#drop-counters) |
| `/api/rooms` | public rooms as JSON when `-public-rooms` is on |
| `/metrics` | aggregate counts in the Prometheus text format when `-metrics` is on; see [Metrics](#metrics) |
| `/healthz` | data-free local TCP/UDP readiness: 200 when ready, 503 otherwise; GET/HEAD only |

### Public rooms

`-public-rooms` is off by default and needs `-http`. When enabled, anyone who can reach the status listener can read
`/api/rooms` without a token, including the online IDs of public-room members that the status page shows to token holders.
`-http-token` still protects every other path. When disabled, `/api/rooms` behaves like an unknown path and returns 404
after the usual token check.

The JSON object contains exactly `version` (server version string), `clients` (the same connected-client count as
`/api/stats`) and `rooms` (an array). Each room contains exactly `id`, `title` (communication ID), `label`, `max`
(capacity), `members` (online IDs), `tags` and `signed_in` (parallel to `members`; see [Display tags](#display-tags)), `age`
(a duration string) and `compat_key` (the room's [compatibility key](#compatibility-keys), `""` for none; from 0.13.0, so a
reader treats a missing field as none). Rooms in `/api/stats` have `compat_key`, `tags` and `signed_in` too. Room and
member order and field values come from the
same one-second snapshot as `/api/stats`. Invite-only rooms are excluded.

`GET` returns `Content-Type: application/json` and `Cache-Control: public, max-age=1`, or `Cache-Control: no-store` when
the URL has a `token` query parameter, so a shared cache does not keep the token as part of its key; fetch it without
`?token=`. `HEAD` returns the same headers with an empty body. The body is encoded once per snapshot and every request
in that second gets the same bytes. Its size grows with rooms × members: with the default limits (4096 connections,
8 rooms each) up to about 32,000 member names, a few hundred KB; with `-max-conns 0` or `-max-player-rooms 0` there is
no bound. Other methods return 405 with `Allow: GET, HEAD`. The endpoint sets no cookies. The status listener
has no request-rate limiter. Apply a request-rate limit at your reverse proxy if you publish the endpoint.

### Metrics

`-metrics` is off by default and needs `-http`. When it is on, `/metrics` answers `GET` and `HEAD` with
`Content-Type: text/plain; version=0.0.4; charset=utf-8` (the Prometheus text exposition format) and
`Cache-Control: no-store`; other methods get 405 with `Allow: GET, HEAD`. It is behind `-http-token` exactly as
`/api/stats` is, and `-public-rooms` does not open it. When it is off, `/metrics` behaves like an unknown path and returns 404
after the usual token check. Values are read into the same one-second snapshot as `/api/stats`, so a value both report is
the same in both. Some metrics have no `/api/stats` field: `re_psn_connections_open`, `re_psn_relay_streams`,
`re_psn_requests_refused_before_sign_in_total`, `re_psn_udp_probes_accepted_total`, `re_psn_relay_datagrams_total`, and
the `re_psn_tcp_refusals_total` reasons other than the first three.

Every family has `# HELP` and `# TYPE` lines. Counters count since start and reset when the server restarts. Labels take
only the fixed values listed here; no online ID, address, room ID or code, title, communication ID or token is ever a label
or a value.

| Metric | Type | Labels | Same as in `/api/stats` |
|---|---|---|---|
| `re_psn_start_time_seconds` | gauge | | when the server started (Unix seconds); `uptime` is the same as a duration |
| `re_psn_relay_enabled` | gauge | | `relay` as 1 or 0 |
| `re_psn_connections_open` | gauge | | open TCP connections on the game port, players and relay legs (what `-max-conns` limits; not in `/api/stats`) |
| `re_psn_players` | gauge | | `clients` |
| `re_psn_players_udp_verified` | gauge | | `verified_players` |
| `re_psn_rooms` | gauge | `visibility`: `public`, `invite_only` | the length of `rooms`; `unlisted_rooms` |
| `re_psn_relay_streams` | gauge | | relay streams from their offer to the end of their splice (not in `/api/stats`) |
| `re_psn_connections_accepted_total` | counter | | `connections_total` |
| `re_psn_tcp_refusals_total` | counter | `reason`: `max_conns`, `max_conns_per_addr`, `max_req_rate`, `banned`, `proxy_header`, `pass_max_unauth_conns`, `pass_max_unauth_per_addr`, `sign_in_timeout` | `tcp_refusals`: `conns`, `conns_per_addr`, `req_rate`. The other reasons are not in `/api/stats`: a connection from a banned address closed at accept (`banned`), a trusted proxy's connection with no valid PROXY header under `-proxy-protocol` (`proxy_header`), a connection refused by `-pass-max-unauth-conns` or `-pass-max-unauth-per-addr`, and one closed for not signing in within the sign-in time under `-require-pass connect` (`sign_in_timeout`) |
| `re_psn_requests_refused_before_sign_in_total` | counter | | not in `/api/stats`: requests refused with ERROR 10 (pass) because their connection had not signed in yet under `-require-pass connect`; the connection stays open, so these are requests, not connections |
| `re_psn_udp_drops_total` | counter | `reason`: `rate_limit`, `source_capacity`, `malformed`, `unauthorized`, `source_mismatch`, `relay_disabled`, `write_error`, `discover_refused`, `relay_no_pass`, `relay_rate` | `udp_drops`, field by field (see [UDP guardrails](udp-guardrails.md#drop-counters)). Not only dropped probes and relay packets: `discover_refused` counts LAN DISCOVER requests refused, and `write_error` counts probe replies, DISCOVER replies and relay forwards whose write failed |
| `re_psn_udp_probes_accepted_total` | counter | | not in `/api/stats`: UDP probes the server accepted, recording the player's UDP endpoint; a reply whose write then failed is also counted as `write_error` in `re_psn_udp_drops_total` |
| `re_psn_relay_bytes_total` | counter | | `relay_bytes` |
| `re_psn_relay_datagrams_total` | counter | | not in `/api/stats`: datagrams the relay forwarded; their payload is in `re_psn_relay_bytes_total`, which also counts stream bytes |
| `re_psn_relay_throttled_bytes_total` | counter | | `relay_throttled_bytes` |
| `re_psn_relay_dropped_bytes_total` | counter | | `relay_dropped_bytes` |

`re_psn_udp_probes_accepted_total` counts every accepted probe, so a player who probes again is counted again;
`re_psn_players_udp_verified` counts the players connected now with an accepted probe. Relay streams carry bytes, not
datagrams, so `re_psn_relay_datagrams_total` counts relayed datagrams only. A later version may add families or reasons; a
scraper ignores ones it does not know.

### Server state

`/api/stats` also reports, for an operator watching a server: `version`, `relay` (whether `-relay` is on), `relay_bytes` (payload the
relay has carried since start; not interface traffic, so it is not a bandwidth figure), `relay_throttled_bytes` (stream bytes a relay
rate cap held back before passing them on; they are in `relay_bytes` too) and `relay_dropped_bytes` (relayed datagram payload dropped by a
cap, also counted under `udp_drops.relay_rate`), `limits` (`max_rooms`, `max_player_rooms`,
`max_conns`, `max_conns_per_addr`, `max_req_rate`, `max_udp_rate`, `relay_rate`, `relay_rate_total`; 0 means no limit, except for `max_rooms`, where 0 allows no rooms; with `-title-rules` also `title_rules_state`,
`loaded` or `reload_failed`, `title_rules`, the rules as written, one entry per title plus one marked `defaults`, and
`title_rules_shown_only`, the rule fields read and shown but not applied, now `["max_players"]`) and `tcp_refusals` (`conns`, connections turned
away because `-max-conns` were already open; `conns_per_addr`, connections turned
away for too many from one address; `req_rate`, connections closed for sending requests too fast). Counts are since start and reset
when the server restarts. They are aggregate: no address and no player appears in these fields. Servers before this change do not
send them, so a reader treats a missing field as "not reported". The page's access rules are unchanged: protected by `-http-token`
when set.

### Verified players

`/api/stats` has `verified_players` (connected players, in a room or not) and, on each room, `verified` (its members) counting
players whose UDP PROBE the server has accepted on this connection: the token matched and, unless `-udp-any-source` is set, the
probe came from the same address as the TCP connection. It shows that the player's UDP path was confirmed once, not that it works
now: a title is advised to send probes about every 15 seconds, but the server does not require it, so there is no time window. A player that
never probes, or probes with a wrong token, is not counted. The status page shows "(N verified)" after a room's member count when
N is above zero.

### Display tags

From 0.14.0, each room in `/api/stats` and `/api/rooms` has two arrays parallel to `members`. Tags are for room members
only: leaderboards show names without them. `tags` holds a display tag for each member who has not signed in: 4 lowercase
hex characters the server draws from a cryptographic random source when the connection becomes a player. `signed_in` is
`true` for a member who holds an accepted [sign-in pass](#sign-in-passes) that still counts, and that member's tag is `""`.
A pass stops counting 60 seconds (the allowed clock skew) after its expiry, unless the game sent a new one, or as soon as a
reload takes its signing key out of the key file. Without `-require-pass connect` the player stays connected and shows its
tag again. Under `-require-pass connect` the server closes the connection at that point instead, so the member leaves the
room rather than turning back into a tag; a revoked account is disconnected in either mode. The mark says only that the
player signed in with some account: a pass is not tied to the name, so anyone with a pass can appear as `Ratchet ✓` while
Ratchet is offline. A member who has not signed in has a tag, except in the rare case that the random source failed, when
the tag is `""` and `signed_in` is `false`. The status page shows `Ratchet ·a3f9` for a tag and `Ratchet ✓` for a signed-in
player; the app shows the same.

A tag is for display only. It lives with the connection, so a reconnect gets a new one; it is never derived from the
player's address, never written to the log and never sent to a game, so the name every game sees is unchanged and the
protocol has no new field. It is not an identity: 16 bits repeat, and anyone can reconnect for another tag. What it shows is
whether the player behind a name is on the same connection as before, and that a player without a mark has not signed in.

**How names are shown.** The server checks no character set in a name (up to 16 bytes), so a name could carry its own
`✓`, `·` or comma, a character that looks like one, or a bidi or zero-width character that reorders or hides the names next
to it. The status page and the app therefore show every player name (room members, room owners and leaderboard leaders)
with only the characters of a PSN online ID: ASCII letters, digits, `-` and `_`. Every other character, and each byte that
is not valid UTF-8, shows as `?`; nothing is removed or cut. So `Ratchet ✓, x` shows as `Ratchet????x ·a3f9`, never as a
signed-in Ratchet and a second player, and no right-to-left or invisible character reaches the page. The mark and the tag
are drawn as elements of their own, after the name. A game whose players use other characters, such as accented or
non-Latin letters, shows `?` for those characters in these views. The rule does not make look-alike names distinct: ASCII
letters such as `I` and `l`, or `O` and `0`, still look alike, so a reader that must be sure of a mark or a tag reads
`signed_in` and `tags`. The JSON keeps every name as the player sent it, except that each byte that is not valid UTF-8
becomes U+FFFD, since JSON text must be UTF-8. The game protocol is unchanged, and the server accepts the same names as
before.

Within one server a name is already held by one player at a time (the HELLO name check, ERROR 8), so two members of a room
never share the same name, compared byte for byte without case. Names that only look alike, such as `Rat_l` and `Rat_I`,
or two names whose different non-ASCII characters both show as `?`, are different names: two signed-in players can look the
same, and only a tag tells players apart who have not signed in. Tags appear only where names already do: the status page and `/api/stats` (guarded by `-http-token` when it is set) and
`/api/rooms` with `-public-rooms`. Besides the tag, those callers now also see whether each player signed in, and when the
mark turns back into a tag outside connect mode, which is about 60 seconds after the player's pass ran out (to about a
second, by polling) unless their game renewed it. A server before this change sends neither array; a reader treats them as
missing.

### Known games

Each room and leaderboard in `/api/stats` keeps `title` (the communication ID the client sent) and adds `label`: for a game in the
server's embedded table (`server/titles.tsv`) `[Name (SERIAL, SERIAL)]`, with `game` (the name) and `serials`; for any other ID,
`label` is the ID and `game` and `serials` are absent. Lists are sorted known games first, by label, then other IDs. The table
is compiled in, never fetched, and changes nothing in the game protocol. A row needs the NP communication ID, the display name
and the serials of discs that were read, all taken from the game's own files (`PARAM.SFO`, the trophy directory). The
communication ID of a row may be the trophy directory's ID; a game whose online code uses another ID shows under that ID until a
row for it is added.

With `-http-token` set, all paths answer 401 unless the request carries the token
(`Authorization: Bearer <token>`, or `?token=<token>`). The one exception is `/api/rooms` while `-public-rooms` is on.
