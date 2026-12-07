# Integrating re-psn into a recompiled game

Start with the runtime your port already uses. re-psn supplies matchmaking rooms, room data/messages, leaderboards,
peer endpoints and optional relay transport. The runtime adapter translates the game's online calls and delivers
callbacks; the game/runtime still implements its gameplay protocol. A successful room join does not establish that
the game's peer traffic, synchronization or proprietary backend works.

## Choose an integration path

| Your project | Start here |
|---|---|
| A ps3recomp port using its NP modules | Keep its existing `np_psnr` bridge and vendored C client; configure and test that path. Do not link a second client copy. |
| Another recomp runtime or a custom online adapter | Vendor the C client, map your runtime's asynchronous operations and implement peer transport around it. |
| A title that has its own game server | Use re-psn as a side service for rooms and leaderboards only: [Running re-psn beside a title's own server](side-service.md). |
| A tool inspecting a running server | Use the optional [HTTP status API](api.md#http); it is separate from the game protocol. |
| A recomp reporting local trophies to the desktop app | Use the separate [desktop framework and trophy SDK](app-framework.md); the adapter still owns its game/HLE semantics. |

This guide was checked against re-psn main `15bb542fd5a27d539781691d5bc9dca16244314b` and ps3recomp
[`de4f090328ea08bef6b2f15caec0b85e343a7ece`](https://github.com/sp00nznet/ps3recomp/tree/de4f090328ea08bef6b2f15caec0b85e343a7ece)
on 2026-11-07. The C example is compiled and run by this repository's required native-client check. Runtime observations
below are source inspection at that pin, not an executed game-compatibility claim. Record your exact server, client,
runtime and title-build revisions when testing; later versions can differ.

The pin is older than `main`. Later changes (player-reported latency, the lobby view, `-relay-force` and server-side peer keys, then the connect policy,
`-no-peer-titles` and sign-in passes) are not
covered by this guide's source inspection and are in v0.5.0 or later, not v0.4.0; see the [CHANGELOG](../CHANGELOG.md).

```mermaid
flowchart LR
  game[Guest online calls] --> adapter[Runtime adapter and callback queue]
  adapter --> client[C client: psnr.c]
  client -->|TCP rooms and scores| server[re-psn server]
  adapter --> sockets[Game-owned peer sockets]
  sockets <-->|Direct UDP or TCP| peer[Other player's peer sockets]
  sockets -.->|UDP probes / optional relay| server
  desktop[Optional desktop/status viewer] -.->|Observation| server
```

The desktop app is not currently a game-control proxy or automatic launcher. Games connect to the server directly.
The app's `re-psn.ini` is not automatically loaded by the C client or the inspected runtime. LAN discovery exists (`psnr_discover`; the app's LAN search),
but the app has no wide-area server discovery, no game-launch profiles and no provider verification, and the
Anonymous/Verified/Both relay admission modes remain planned. Relay sign-in passes (`-require-pass relay`) are a separate,
server-side feature.

## First: test the server and C client without a game

From the repository root, use Go and a C compiler. The server module's minimum Go version is in [go.mod](../go.mod);
the combined app checks require the newer version in [app/go.mod](../app/go.mod). On Linux, `nix develop` supplies
the pinned development tools.

Terminal 1, loopback only, HTTP off and memory storage:

```sh
go run ./server -addr 127.0.0.1:36100 -http "" -db off
```

Terminal 2, build and run the [minimal C example](../client/examples/minimal.c):

```sh
cc -std=gnu11 -Wall -Wextra -Iclient client/psnr.c client/examples/minimal.c -o /tmp/re-psn-minimal
/tmp/re-psn-minimal 127.0.0.1 36100 demo_one
```

Success prints `HELLO user=...` and `ROOM_LIST total=... count=...`, then closes the connection. The example uses the
synthetic communication ID `RE-PSN-DEMO`, advertises peer port zero and has no peer socket. An empty list is expected
on a fresh server. It demonstrates blocking setup and reply ownership, not an engine frame loop or multiplayer gameplay.
It reads no game data and connects only to the HOST you give it.

On Windows, from a Developer Command Prompt (Visual Studio C++ tools), the same example builds with MSVC:

```bat
cl /W4 /std:c11 /Iclient client\psnr.c client\examples\minimal.c ws2_32.lib
```

CI compiles and links the client with MSVC on Windows but does not run it there.

For an automated check that builds its own temporary loopback server and fails if native execution skips:

```sh
python3 tools/check_conformance.py --require github.com/sp00nznet/psnr/server:TestCClient -- go test -count=1 -json ./server -run '^TestCClient$'
```

The test runs the existing multi-client conformance client and this example, including invalid arguments and empty/
populated room lists. For the C client plus the three Go app-client scenarios, use `python3 tools/loopback.py --race`;
see [testing.md](testing.md) for prerequisites, deadlines and coverage limits. Neither check runs a game or proves NAT
reachability. These commands were exercised on Linux; use the PR's hosted results for platform-specific evidence.

## Existing ps3recomp ports

### Build and initialize the existing bridge

At the inspected pin, the runtime CMake source collection already includes the NP bridge and vendored client. A port
using the standard runtime target should retain its normal HLE initialization, system-module registration and NID
setup. There is no separate re-psn CMake switch to turn on. Avoid duplicate `psnr.c` objects or a second client manager.
Check your port's modified build and launch code rather than assuming every project follows the template.
[Runtime CMake](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/CMakeLists.txt#L29-L45),
[project template](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/templates/project/CMakeLists.txt#L69-L99).

### Configure before process startup

For a portable baseline, set the environment before starting the executable. Keep the normal executable arguments
required by your own port. Run two instances in separate terminals with different names and peer ports:

```sh
# Terminal A: replace ./your-recompiled-game with your own port's executable and usual arguments.
PS3_NET_ONLINE=1 PSNR_SERVER=127.0.0.1:36100 PS3_NP_ONLINE_ID=DevOne PS3_NET_P2P_PORT=3658 ./your-recompiled-game

# Terminal B
PS3_NET_ONLINE=1 PSNR_SERVER=127.0.0.1:36100 PS3_NP_ONLINE_ID=DevTwo PS3_NET_P2P_PORT=3659 ./your-recompiled-game
```

PowerShell equivalent for the first instance; use another window with `DevTwo` and port `3659` for the second:

```powershell
$env:PS3_NET_ONLINE = '1'
$env:PSNR_SERVER = '127.0.0.1:36100'
$env:PS3_NP_ONLINE_ID = 'DevOne'
$env:PS3_NET_P2P_PORT = '3658'
& .\your-recompiled-game.exe
```

The inspected bridge checks whether variables are present: `PS3_NET_ONLINE=0` still enables its online path when
`PSNR_SERVER` is set. Remove the online variables for an offline run, and restart the process after changing cached
configuration. Use a valid online name starting with a letter, 3–16 letters/digits/`-`/`_`, and peer port 1–65535.
That name rule is the desktop app's and this guide's advice. The server itself only needs a non-empty communication ID (12 bytes
at most) and takes a name of up to 16 bytes as sent, empty included. It compares names without regard to case, and the C client
refuses longer ones (`psnr_connect` returns NULL). The port parser does not validate that range for you. `PSNR_SERVER` is a host or IPv4 address with an optional port
(default 36100), not an HTTP URL. The C transport uses IPv4; use a name resolving to IPv4 or an IPv4 literal.
[Setup and enable checks](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/np_psnr.c#L60-L100).

The boot test runner implements `--psnr` and `--username`; the standard project launcher at this pin does not. Add
those flags only if your launcher parses them and calls `np_psnr_setup` before the first environment lookup. Explicit
setup can override inherited endpoint/name settings; do not advertise universal flag precedence without checking your
launcher. Leave tracing unset unless needed: `PS3_NET_TRACE=0` still enables presence-based tracing.
[Boot runner](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/runtime/ppu/tests/boot_main.cpp#L1093-L1112),
[template launcher](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/templates/project/main.cpp#L405-L450).

### Let the host refuse a connection

A runtime that restricts where a game may connect can register one callback with `psnr_set_connect_policy(fn, user)` before the first
`psnr_connect`. The client asks it before it opens a TCP connection: for the server connection (once per resolved address, with the
host as typed) and for each relay leg. The callback returns nonzero to allow and 0 to refuse. A refused address is skipped; if every
address is refused, `psnr_connect` returns NULL and `psnr_connect_error()` is `PSNR_E_POLICY`. A refused relay leg returns -1 and opens
no socket. With no callback registered nothing changes. The registration is process-wide and not locked, so set it from the thread
that connects, and do not call the library from inside the callback. It does not cover `psnr_discover` or the title's own P2P socket.

### Preserve callback and connection ownership

Matching2 context start or Score title-context creation initiates the shared connection. It uses the title's NP
communication ID, a 12-byte protocol field such as `NPWR00001_00`; a disc/product ID is not a substitute. Keep the same
actual communication ID across participating instances. The inspected bridge owns one process-global client, scoped
by its first connection, rather than one independent connection for each guest context.

`cellSysutilCheckCallback` pumps network completions and then drains guest callbacks. Score polling/waiting can also
pump the bridge. Preserve the runtime's synchronization and guest completion queues; do not call guest callbacks
directly from an arbitrary host network thread or assume the entire bridge has one exclusive caller.
[Connection lifecycle](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/np_psnr.c#L120-L173),
[sysutil pump](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/system/cellSysutil.c#L216-L229),
[Score pump](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/sceNpScore.c#L139-L160).

At this pin the bridge attempts connection once per process and provides no general reconnect/shutdown API. Start the
server first; restart the game after an initial connection failure or disconnect. NP manager ONLINE reflects startup
configuration, not a completed handshake or authenticated identity. Check the actual server HELLO and title callbacks.
Public-room formats align by source comparison; current server invite-code operations do not have a Matching2 bridge
API here. NP room flags/passwords do not automatically become re-psn invite codes.
[Manager status](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/sceNp.c#L246-L274),
[room translation](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/sceNpMatching2.c#L1124-L1165).

## Direct C/C++ integration

Vendor [psnr.c](../client/psnr.c) and [psnr.h](../client/psnr.h) from the **same reviewed commit**, preserving the
[licence](../LICENSE) and [credits](../NOTICE.md). Compile the `.c` file as C and include the header from C++ through
its existing `extern "C"` guards. Windows links Winsock (`ws2_32`); a MinGW-w64 build uses the same compile inputs
with `-lws2_32` and an `.exe` output. Do not infer MSVC/MinGW runtime validation from a Linux test result. The
local trophy SDK adds `psnr_app.c` and `psnr_app.h`; the optional `make install` and CMake routes are in
[the client quick start](sdk.md).

For a CMake target, adapt the paths and existing executable target:

```cmake
add_library(re_psn_client STATIC vendor/re-psn/psnr.c)
target_include_directories(re_psn_client PUBLIC vendor/re-psn)
target_compile_features(re_psn_client PUBLIC c_std_11)
if(WIN32)
  target_link_libraries(re_psn_client PUBLIC ws2_32)
endif()
target_link_libraries(your_game_target PRIVATE re_psn_client)
```

The public C declarations are the integration surface. The desktop Go client lives under `app/internal/client`;
Go's `internal` boundary makes it unsuitable as an external SDK import. The standalone Go server is not an embeddable
game library. Other languages need an FFI wrapper or a separately tested implementation of [the wire protocol](api.md).

### Own the client and every returned message

| Operation | Adapter responsibility |
|---|---|
| Connect | Call `psnr_connect`, supplying the real communication ID, player name and actual bound peer port; handle NULL. DNS, TCP and HELLO setup can block. |
| Send | Save the nonzero ID returned by `psnr_send` in a pending-request table. It transmits synchronously and may wait for writability. |
| Pump | Call `psnr_poll` regularly; 1 returns a message, 0 means nothing ready, -1 means disconnected after queued messages are drained. Its HEARTBEAT carries the player's round trip, timed from the library's own calls (`psnr_rtt_ms`); it is off until you call `psnr_report_rtt(c, 1)`, which is recommended. |
| Complete | `req == 0` is a push; otherwise correlate by the returned request ID. Validate type and payload length before decoding big-endian fields. |
| Release | Call `psnr_msg_free` for every returned message, including errors, pushes and late replies. Copy any data retained after dispatch. |
| Close | The serialized owner calls `psnr_close`; invalidate pending guest requests and cached room/member IDs. Close application-owned peer/relay sockets separately. |
| Sign in (optional) | Only if the player has a sign-in pass and the server wants one (`psnr_pass_hint(c)` after connect, or `PSNR_CAP_PASS_RELAY` in GET_CAPS; both are hints, and the player's own setting decides whether to send a pass). Call `psnr_auth(c, pass, len, timeout_ms)` after `psnr_connect` and before any other request when the hint is set. The library sends the bytes it is given (1 to `PSNR_PASS_MAX` = 2048) and never fetches, stores, parses or logs them; do not log them yourself. It returns `PSNR_AUTH_OK` (0), the server's ERROR code (`PSNR_E_PASS` 10, `PSNR_E_NAME_TAKEN` 8, or `PSNR_E_BAD_REQUEST` from a server that has no pass settings) or a negative `PSNR_AUTH_E_*` for a local failure. Call it again with a new pass before the current one expires; under `-require-pass connect` the server closes the connection soon after expiry, and under `-require-pass relay` only relay use stops. It sends synchronously and then waits up to `timeout_ms` for the reply, so it can block longer than `timeout_ms`; run it on the networking owner. |
| Discover (optional) | `psnr_discover(port, timeout_ms, out, max)` broadcasts one UDP request from its own temporary socket and returns the LAN servers that answered; it blocks for up to `timeout_ms`, so run it on the networking owner, not in a frame callback. Discovery is opt-in on the server: only servers started with discovery on answer. It does not cross subnets or client-isolated Wi-Fi, and on Windows it broadcasts to 255.255.255.255 only. Keep a manual `host:port` path. |

Use one serialized owner for each `psnr_client`. For a new adapter, keep transport work on a host networking owner
with queues to/from the guest callback thread, rather than putting potentially blocking work in a timing-sensitive
frame/callback path. The library creates no threads. Polling receive work does not wait for new data, but automatic
heartbeat transmission can wait on socket writability. It is not a hard-real-time API or an independently running
heartbeat timer. Poll regularly enough to send the 20-second idle heartbeat before the server's 90-second idle timeout.

`psnr_call` is convenient for the synthetic example and setup: its reply-wait timeout starts **after** transmission,
does not bound DNS/connect/send, and does not cancel a request. A late reply can still arrive; a timed-out room creation
may already have happened. Do not blindly retry side-effecting operations. `psnr_connect_error` is process-global last
HELLO diagnostic state and can retain a prior error on an earlier-stage failure; it is not a definitive cause for
every NULL return. Serialize connect attempts and reads of this shared diagnostic across clients. Plan and test
cancellation/shutdown behavior rather than assuming a timeout interrupts all I/O.

On Windows, preserve SOCKET width for returned stream handles and close them with `closesocket`. Coordinate Winsock
lifetime with the host runtime: this C-client snapshot calls `WSAStartup` on connect and does not balance it with
`WSACleanup`. These are current API constraints, not automatic cleanup or reconnection guarantees.

### Read payloads with the decoders
`psnr.h` has bounds-checked decoders for the payloads titles read most: `psnr_room_joined_parse` (ROOM_JOINED, with a member
cursor read by `psnr_member_next`), `psnr_member_parse` (one member entry, as in MEMBER_JOINED after its `room_id`),
`psnr_room_list_parse` with `psnr_room_next` (ROOM_LIST) and `psnr_ranking_parse` with `psnr_rank_next` (RANKING). Each checks every
length against the message before it reads a field and returns 0 for a short, damaged or over-long payload. A cursor starts
valid and `next` returns 1 per entry, then 0. Blob pointers in a result point into the `psnr_msg` and are valid until
`psnr_msg_free`; `online_id` fields come out NUL-terminated and printable. Names you send are limited to 12 bytes
(`comm_id`) and 16 (`online_id`): `psnr_connect` returns NULL for a longer one instead of cutting it, and a name read
from a payload is not necessarily NUL-terminated, so copy it into a `char[PSNR_ONLINE_ID_MAX + 1]` (the decoders do).
Other payloads (HELLO_ACK, ROOM_ACCESS, PEER_KEY, SCORE_RECORDED, the relay messages) are still read by hand with the
`psnr_get*` helpers; the layouts are in [api.md](api.md).

### Translate operations deliberately

Use [api.md](api.md) for payloads, reply/push formats and refusal codes. Map room create/search/join/leave, data/message
updates and scores to the game's expected results and asynchronous callbacks. Treat request IDs, room IDs, member IDs
and user IDs as different fields. Metadata blobs are capped at 4096 bytes. SEARCH_ROOMS omits full and invite-only
rooms; a room can disappear or fill between search and join. A successful HELLO grants no external identity proof or
PSN ticket. Capability flags and exact source pins matter: HELLO has no general protocol-version negotiation field.

On disconnect, complete/cancel pending guest work appropriately and rebuild session state after a deliberate reconnect.
The direct C library does not restore membership. Client disconnect removes live membership; server restart loses
in-memory rooms and scores. Do not promise persistence, authenticated accounts, voice audio, rollback/synchronization,
or a publisher's backend merely because rooms work.

### Compatibility keys

Players of one game can run different builds and different mod sets, and a room that mixes them desyncs. If your game can
tell builds or mod sets apart, give the server a compatibility key: the server then lists and lets players join only rooms
made by players with the same key (after 0.12.0; [api.md](api.md#compatibility-keys) has the rules,
[protocol.md](protocol.md#75-compatibility-keys) the bytes).

1. After `psnr_connect` (and `psnr_auth`, when the server wants a pass), send GET_CAPS and check `PSNR_CAP_COMPAT_KEY`.
2. Call `psnr_set_compat_key(c, key, timeout_ms)` once, before the first CREATE_ROOM, SEARCH_ROOMS, JOIN_ROOM or
   JOIN_BY_CODE. It returns 0 when the server took the key. `PSNR_E_BAD_REQUEST` means an older server (or a second,
   different key on the same connection): rooms are not filtered, so a modded game should not offer public rooms there,
   or should warn the player.
3. A join that answers `PSNR_E_INCOMPATIBLE` (11) is a room for another version or mod set. Say so: "This room needs a
   different version or mods." Retrying does not help.

Build the key the same way on every machine, from what decides whether two copies of the game stay in sync, and from
nothing else:

- **Use:** the game's build id (the version string or build number the game already shows, or a hash of its executable
  that the game computes itself), then the ids of the installed mods that change gameplay, each with its version, sorted
  bytewise so the install order does not matter.
- **Never use:** file paths, folder names, user or account names, online IDs, machine or hardware ids, dates, or anything
  else that differs between two players with the same build and mods, or that says something about the player. The key is
  shown on the server's status page and in its JSON to anyone who can read them.
- **Format:** hash the list and send the hash as printable text, for example the first 16 bytes of SHA-256 in lowercase
  hex (32 characters). The key may be 1 to 64 bytes from `!` to `~` (no spaces). An optional short prefix such as `v2-`
  lets you change the recipe later without two recipes colliding.

For example, the text hashed for build `1.05` with two mods could be the lines `build=1.05`, `mod=better-ai@2.1` and
`mod=hd-hud@1.0`, joined with newlines in that sorted order.

An unmodded game has a choice. If it sends no key, it plays with every other player who sends none, including those with
clients from before keys. If builds of the unmodded game cannot play together either, send a key from the build id alone.
Mods that change nothing for the other players (for example a texture pack) can be left out of the list, so their users
still meet everyone else.

### When the connection drops

`psnr_poll` returns -1 once the queued messages have drained, and the library never reconnects by itself. The recipe:

1. Treat every pending request ID as unanswered. Its outcome is unknown: the server may have applied it before the drop.
2. Call `psnr_dead_reason(c)`. `PSNR_DEAD_PEER_CLOSED` means the server closed the connection (a restart, or a second HELLO
   with the same name from the same IP, which replaces it). `PSNR_DEAD_IO_ERROR` means a read or write failed, and
   `psnr_last_os_error(c)` gives the OS error. `PSNR_DEAD_SEND_TIMEOUT` means a write waited `PSNR_SEND_TIMEOUT_MS` (5 s)
   for the socket to accept data. `PSNR_DEAD_NOMEM` means an allocation failed. `PSNR_DEAD_QUEUE_FULL` means more messages were waiting for `psnr_poll` than `PSNR_MAX_QUEUED_MSGS` (4096) or `PSNR_MAX_QUEUED_BYTES` (4 MiB) allow.
3. Call `psnr_close(c)`.
4. Connect again with `psnr_connect_timeout`, with the same name or a new one. Use a timeout here so the UI thread is not held.
5. Rebuild the session state. The new connection is in no room, and the old room membership, member IDs and pending request
   IDs are gone. Rejoin or recreate rooms from the replies you get, not from what you remember.

Never blindly retry side-effecting requests (CREATE_ROOM, JOIN_ROOM, SET_ROOM_DATA, ROOM_MESSAGE, RECORD_SCORE). Ask the
player or the game's own logic whether to repeat them, and check the state first. A `psnr_send` that returns 0 has already
marked the connection dead, so go straight to step 2.

### Mapping the NP calls

This section says which re-psn messages a title's NP calls would map onto. It names API families, not individual
functions. No NP function name was confirmed against this repository or a public SDK reference, so the exact `sce*`
names and `SCE_NP_*` constants must come from the title's own SDK headers and the port's bridge code. The
[existing ps3recomp bridge](#existing-ps3recomp-ports) at the inspected pin is the reference for what a port already does.

Every row below is **suggested, not tested in a title**. Neither this file nor [features.md](features.md) records a title
run of this mapping. The room and score rows are covered by server tests, which test the server, not a title.

#### NP call -> re-psn message -> notes

| NP call family | re-psn message | Notes | Status | Source |
|---|---|---|---|---|
| Matching2 context start; Score title-context creation (connection start) | HELLO (0x01) -> HELLO_ACK (0x81) | Sends the 12-byte communication ID and the 16-byte online ID. A name held by another player gets ERROR 8. HELLO_ACK grants no identity proof or PSN ticket. | suggested, not tested in a title | [api.md](api.md), Session; this file, Direct C/C++ integration |
| Matching2 create room | CREATE_ROOM (0x10) -> ROOM_JOINED (0x90) | Creator becomes owner. Each external, internal and member-data blob is at most 4096 bytes (else ERROR 1). | suggested, not tested in a title | [api.md](api.md), Rooms|
| Matching2 search room | SEARCH_ROOMS (0x11) -> ROOM_LIST (0x91) | Lists the title's rooms that are not full and not invite-only, oldest first; `start` is 0-based. A reply holds as many rooms as fit one packet: while the rooms read so far are fewer than `total` and the last reply was not empty, ask again with `start` = the rooms already read. A room can fill or disappear before the join. | suggested, not tested in a title | [api.md](api.md), Rooms; this file, Direct C/C++ integration|
| Matching2 join room | JOIN_ROOM (0x12) -> ROOM_JOINED (0x90) | Joining a room the caller is already in returns the room again. An invite-only room cannot be joined by ID (ERROR 2). | suggested, not tested in a title | [api.md](api.md), Rooms|
| Matching2 leave room | LEAVE_ROOM (0x13) -> OK (0x93) | The room closes when the last member leaves or disconnects. Disconnecting removes live membership; it is not restored on reconnect. | suggested, not tested in a title | [api.md](api.md), Rooms; this file, Direct C/C++ integration|
| Matching2 set room data (external, internal) | SET_ROOM_DATA (0x14) -> OK (0x93) | Owner only. `which` 0 = external, 1 = internal, 2 = flags (4-byte u32). Searchers see external data and flags. | suggested, not tested in a title | [api.md](api.md), Rooms|
| Matching2 send room message | ROOM_MESSAGE (0x15) -> OK (0x93) | `to` is a member ID, or 0 for everyone except the sender. Recipients get ROOM_MSG (0xA4). | suggested, not tested in a title | [api.md](api.md), Rooms|
| Matching2 kick member | KICK_MEMBER (0x16) -> OK (0x93) | Owner only. The kicked member gets KICKED (0xA5). A kicked member can rejoin: `KICK_MEMBER` does not block it. | suggested, not tested in a title | [api.md](api.md), Rooms; [features.md](features.md) `rooms-basic` |
| Matching2 callbacks for room events | Pushes MEMBER_JOINED (0xA1), MEMBER_LEFT (0xA2), ROOM_DATA (0xA3), ROOM_MSG (0xA4), KICKED (0xA5) | Pushes carry `req` 0 and go to every member except the one who acted, with two exceptions: a ROOM_MSG with `to` set goes to that member only, and the owner who kicks a member also gets MEMBER_LEFT. KICKED goes to the kicked member only. The adapter queues them for the guest callback thread. Member entries carry the `ip` and `p2p_port` to use for that peer. | suggested, not tested in a title | [api.md](api.md), Rooms; this file, Direct C/C++ integration|
| Score record score | RECORD_SCORE (0x20) -> SCORE_RECORDED (0xB0) | Keeps each player's best score; a tie goes to the earlier score. `order` 0 = higher is better, 1 = lower is better. The first record on a board sets its order, so the title must send it. `comment` is at most 64 bytes. Boards are in memory and a restart empties them; a title has at most 1000 boards and a board 10000 players, and a record past either gets ERROR 6. | suggested, not tested in a title | [api.md](api.md), Leaderboards; [features.md](features.md) `scores-boards` |
| Score ranking by range | GET_RANKING (0x21) -> RANKING (0xB1) | `start` is a 1-based rank; `count` is at most 100. | suggested, not tested in a title | [api.md](api.md), Leaderboards|
| Score ranking by online ID | GET_RANKING_BY_ID (0x22) -> RANKING (0xB1) | One row per requested ID, in request order, at most 100 IDs. An ID with no score gets rank 0 and score 0. | suggested, not tested in a title | [api.md](api.md), Leaderboards|

#### Not covered

These are not offered by the protocol. A bridge must not claim them, and a title that needs them has to use another
service or stay offline for them.

- **Friends, presence, invites, join-a-friend, player history and block list** (the sceNpBasic family): planned, not in the
  server. [features.md](features.md) `players-friends`; [ROADMAP.md](../ROADMAP.md).
- **Optional accounts and sign-in**: the server can check optional sign-in passes (`-require-pass`), but there is no login
  service and names are still unauthenticated; the default is one name per player. [features.md](features.md) `players-accounts`, `net-pass-connect`.
- **Tickets and real PSN authentication**: HELLO grants no identity proof or PSN ticket, and the server issues none.
  this file, Direct C/C++ integration; [architecture.md](architecture.md), Medius.
- **Lobbies and profile-specific sessions, transport and data paths** (`medius-*`): planned or later, not implemented.
  [features.md](features.md) `medius-transport`, `medius-lobby`, `medius-data`, `medius-multititle`; [ROADMAP.md](../ROADMAP.md), Medius.
- **World lists** (and Medius worlds): the protocol has no world list and no message for one. [architecture.md](architecture.md) and
  [medius-scope.md](medius-scope.md) say Medius worlds, parties and memberships are not assumed to be equivalent to rooms. Not offered.
- **Matching2 room passwords, private slots and join by room ID as a private room**: planned. [features.md](features.md) `rooms-private`.
- **Invite codes through a Matching2 bridge**: the server has SET_ROOM_ACCESS, JOIN_BY_CODE and GET_ROOM_ACCESS (0x17-0x19,
  [api.md](api.md), Rooms), but this file says no Matching2 bridge API exposes them at the inspected pin (see Existing ps3recomp ports). NP room
  flags or passwords do not become invite codes.
- **Signaling beyond the UDP helpers**: connection checks and UPnP are planned or later ([features.md](features.md) `net-checks`,
  `net-upnp`). Peer keys are on the server, but no client uses them yet and nothing is tagged on the wire
  ([features.md](features.md) `net-peer-keys`). Relay streams need the server's `-relay` option and a real relay path
  ([api.md](api.md), Relay).
- **Durable rooms and scores**: in memory only; the SQLite option is planned ([features.md](features.md) `store-sqlite`).
- **Live room handover after a server loss**: declined ([features.md](features.md) `ha-handover`).
- **Voice audio, rollback or synchronization, and a publisher's backend**: not offered (this file, Direct C/C++ integration).
- **Hosting for friends on your own machine**: this guide covers a local server smoke test and pointing a recompiled game
  at the host with `PSNR_SERVER`. For deployment and making the host reachable from another machine, see [Running the server](running.md)
  and [Connecting](connecting.md). re-psn offers no account of its own.

#### Error codes for a bridge

The codes below are the protocol's `PSNR_E_*` values in [psnr.h](../client/psnr.h) (meanings in [api.md](api.md), Session,
error table). The right-hand column is a **recommendation**, with the reason for it: a category of NP error to return to
the title. The exact `SCE_NP_*` constants must be taken from the title's SDK headers; none is named here, and none was
checked against a header in this repository.

| Code | Protocol meaning | Recommended NP error category | Reason | Source |
|---|---|---|---|---|
| 1 `PSNR_E_BAD_REQUEST` | malformed, or a value out of range | invalid argument | The caller passed bad data. Retrying the same call fails the same way. | [api.md](api.md), Session, error table; [psnr.h](../client/psnr.h) |
| 2 `PSNR_E_NOT_FOUND` | not found | not found (room or ID) | The room or ID is gone, or the room is invite-only and was joined by ID. Searching again is the useful next step. | [api.md](api.md), Session, error table|
| 3 `PSNR_E_ROOM_FULL` | room full | capacity or room-full | The room has no free slot. Retry only after a new search. | [api.md](api.md), Session, error table; [psnr.h](../client/psnr.h) |
| 4 `PSNR_E_NOT_OWNER` | not the room owner | not allowed (permission) | Only the owner may set data or kick. A retry without ownership changes nothing. | [api.md](api.md), Session, error table|
| 5 `PSNR_E_NOT_IN_ROOM` | not in that room | invalid state (not a room member) | The call assumed membership that the server no longer has, often after a disconnect. Rebuild the room state before retrying. | [api.md](api.md), Session, error table; this file, Direct C/C++ integration |
| 6 `PSNR_E_LIMIT` | room limit, or the player is in too many rooms, or (JOIN_ROOM, JOIN_BY_CODE, SET_ROOM_DATA) the room's state would not fit one ROOM_JOINED reply; for a score request, the score store failed, or a title, board or player limit was reached | resource limit for rooms; for scores, a service or internal failure (store failed) or a resource limit (title, board or player limit) | The same code covers several cases. Use the request type to choose the category. A store failure may succeed later; a room, join, title, board or player limit does not clear by itself. | [api.md](api.md), Session, error table; [psnr.h](../client/psnr.h) |
| 7 `PSNR_E_NO_HELLO` | no HELLO yet | not connected (session not set up) | Normally a bridge bug or a dropped session. Connect and sign in again before retrying. | [api.md](api.md), Session, error table|
| 8 `PSNR_E_NAME_TAKEN` | another player on the server has the name | sign-in refused, name in use | The title should show a sign-in failure. Retrying with the same name is refused again. | [api.md](api.md), Session, error table; [psnr.h](../client/psnr.h) |
| 9 `PSNR_E_NO_RELAY` | the server runs without `-relay`, or the relay is off for either player's title (`-no-peer-titles`, or a `-title-rules` entry with `peer` or `relay` false) | transport unavailable or not supported | Only relay streams fail. Fall back to a direct path, or report the stream as unavailable. | [api.md](api.md), Relay; [psnr.h](../client/psnr.h) |
| 10 `PSNR_E_PASS` | a sign-in pass is refused (AUTH), or needed (a relay stream, or any request before AUTH under `-require-pass connect`) | not authorized or sign-in refused | The pass is malformed, expired, for another server, unknown, revoked or lacks the scope. Retrying the same pass fails again; get a new one. | [api.md](api.md), Sign-in passes; [psnr.h](../client/psnr.h) |
| 11 `PSNR_E_INCOMPATIBLE` | JOIN_ROOM or JOIN_BY_CODE: the room's compatibility key is not the player's | not allowed, or a version mismatch if the SDK has one | The room needs a different version or mods; tell the player so. Retrying does not help. | [api.md](api.md), Compatibility keys; this file, [Compatibility keys](#compatibility-keys) |

## Peer sockets, NAT and relay

The adapter owns the actual game-facing peer sockets. Send `psnr_probe_packet` from the **same UDP socket** that will
carry that player's peer traffic, to the endpoint from `psnr_server_addr`. Probing from an unrelated temporary socket
discovers the wrong mapping. Announce the bound peer port in HELLO, send periodic probes and peer punches as needed,
and consume `psnr_is_control` / `psnr_probe_reply` traffic before delivering gameplay bytes. The helpers format/read
packets; your transport must schedule I/O, track peer routes and distinguish control from game data.

On receive, recognize and validate relay datagrams from the expected server endpoint before applying a generic
control-packet discard. Unwrap their sender/payload, consume probe replies and punch/control traffic, then deliver
only gameplay bytes with the correct peer identity. Blindly discarding every `psnr_is_control` match first would
discard relay datagrams too. Unwrap with `psnr_relay_unwrap_from(c, src_ip, src_port, ...)` and pass the source address
the UDP socket reports for each datagram: it returns 0 unless the datagram came from the server's UDP address
(`psnr_server_addr`). A title must check the source address of every 0x03 datagram. Any room member knows every other
member's endpoint and can send a relay-shaped datagram straight to the title's UDP port with any sender it names.
`psnr_relay_unwrap` does not check the source: prefer `psnr_relay_unwrap_from`.

The current C helpers assume IPv4 and derive the probe target from the connected server endpoint. Keep the server's
game TCP/UDP address and port aligned as seen by the client for that path. A separate UDP endpoint needs explicit
adapter support. Each local instance needs its own name and peer port; duplicate names on one
source address replace the older connection. The server's UDP source check requires the same source IP as TCP unless
the operator explicitly enables its exception. See [connecting.md](connecting.md) and [running.md](running.md).

Server-bound probes and relay datagrams share the host's per-source-IP UDP allowance: by default 1000 packets/second
with the same-size burst. Players behind one NAT share that allowance across source ports; direct peer-to-peer packets
do not traverse this server limiter. Avoid busy probe loops and test the configured budget with your actual relay
traffic. A zero setting disables the limiter; this is not source authentication or a byte budget. See
[UDP guardrails](udp-guardrails.md) for configuration, drop counters and capacity limits.

With server `-relay`, handle relay capability, ROUTE/STREAM_OFFER pushes and datagram wrapping/unwrapping or separate
stream sockets. Fallback is transport policy, not an automatic property of calling `psnr_connect`. The inspected
ps3recomp runtime already contains optional relay hooks, even though some upstream prose says game traffic is never
relayed. Test the path your own build actually uses. This repository's `psnr_stream_connect` and `psnr_stream_accept`
share one `timeout_ms` budget across TCP connect, setup writes and the complete READY reply. Interrupted waits retry
with the remaining budget; a negative timeout waits without a deadline, including after interruptions. They return a
blocking raw stream on success, whose later I/O deadlines belong to the caller.
The pinned runtime's separate helper timeout parameters do not bound all connect/write/body-read operations.
[Runtime socket hooks](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/np_psnr.h#L68-L104),
[relay policy](https://github.com/sp00nznet/ps3recomp/blob/de4f090328ea08bef6b2f15caec0b85e343a7ece/libs/network/np_psnr.c#L390-L420).

Do not implement gameplay over the optional HTTP status port. It is observability, and `/healthz` only checks local
serving readiness. Neither establishes peer reachability or title compatibility. A TCP reverse proxy does not forward
the game's UDP automatically; preserve the player's real source address and follow the operator's proxy instructions.

## Acceptance checks before claiming a title works

1. Native example/conformance: exact pinned client compiles, HELLO and room requests succeed on loopback.
2. Two title instances: distinct names/peer ports, correct communication ID, expected room create/search/join/leave,
   data/messages and Score callbacks on the appropriate guest thread. Record actual outcomes, not just NP ONLINE.
3. Peer transport: exchange the game's real payloads, handle host/member departure and reconnect behavior. A room-only
   test does not cover this step.
4. Two machines and network cases: LAN, then an authorized real-router direct/punched path and relay path, including
   relay-off failure. The [Docker NAT lab](../lab/README.md) is synthetic transport evidence, not a game test.
5. Failure handling: server unavailable at startup, refused HELLO, stalled I/O, truncated/unexpected frames, full/missing
   rooms, disconnect, server restart and shutdown. Check frame timing and pending callback cleanup.

For a compatibility report record source/build revisions, OS/compiler, communication ID, tested features, instance/
network topology and exact pass/fail limits. Keep game assets local; publish no keys, saves or private logs. Redact
tokens, addresses and user-specific paths from shared diagnostics. Preserve runtime-specific vendoring adaptations:
at the inspected pin ps3recomp's C client retains host send-flag changes around the otherwise aligned client API.

## Troubleshooting

| Symptom | Check |
|---|---|
| NP says ONLINE but no rooms or server HELLO | ONLINE can mean configuration only; verify bridge linkage/startup, endpoint, context creation and actual handshake. |
| Changing flags/environment has no effect | Confirm the launcher implements those flags; set variables before cached lookup and restart after the bridge's one attempted connection. |
| Starting instance B disconnects A | Use different online names and peer ports; same-address name reuse is reconnect takeover. |
| Search is empty | Check actual NP communication ID, both source pins, full/private-room filtering and that the other instance created a room. |
| Joined room but game stalls | Check guest callback dispatch, actual peer socket mapping, control filtering and gameplay synchronization; test direct and relay transport separately. |
| Idle disconnect or a frame stall | Check serialized pump ownership, heartbeat scheduling and blocking send/call work; reply-wait timeout is not a full-operation deadline. |
| HTTP status fails but the game works | HTTP is a separate opt-in listener/token path; use game-protocol results to assess the control connection. |
