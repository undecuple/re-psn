# Write your own runtime adapter

This page is for a port that does not use ps3recomp's NP modules: another static recompiler, a hand decompilation or
PC port, or a custom HLE layer. Such a port needs its own adapter between the game's online calls and re-psn's C client.
The page walks through one, step by step. For a ps3recomp port, use [Add re-psn to a ps3recomp port](recomp-quickstart.md)
instead: its bridge is already written.

Everything here was checked against `client/psnr.h` and `client/psnr.c` at this revision. The example,
[`client/examples/guide/adapter.c`](../client/examples/guide/adapter.c), is compiled and run against a loopback server
by `TestGuideExamplesMatchTheGuideAndBuild`, which CI runs on Linux. It uses POSIX threads, so the test does not build
it on Windows. It is an example, not a library: copy the parts you need. Nothing on this page says that a particular game works
with re-psn, or that any third-party toolchain other than ps3recomp does.

## Contents

- [The shape of an adapter](#the-shape-of-an-adapter)
- [The threading model the C client supports](#the-threading-model-the-c-client-supports)
- [Connecting](#connecting)
- [Mapping a lobby API to psnr calls](#mapping-a-lobby-api-to-psnr-calls)
- [Turning server errors into the game's error codes](#turning-server-errors-into-the-games-error-codes)
- [Peer transport](#peer-transport)
- [Disconnects and shutdown](#disconnects-and-shutdown)
- [What to test before claiming a title works](#what-to-test-before-claiming-a-title-works)
- [Other languages](#other-languages)
- [Run the example](#run-the-example)

## The shape of an adapter

The C client has no threads and no callbacks of its own. You send a request with `psnr_send`, and the reply comes back
later out of `psnr_poll`, together with server pushes such as "a member joined". The adapter turns that into what the
game expects: asynchronous calls whose callbacks run on the game's own thread.

```mermaid
flowchart LR
  guest[Game thread: guest calls] -->|request queue| worker[Worker thread: owns the psnr_client]
  worker -->|psnr_send / psnr_poll| server[re-psn server]
  worker -->|completion queue| dispatch[Game thread: dispatch]
  dispatch --> cb[Guest callbacks]
```

1. **Guest call.** The game calls something like "create room". The adapter copies the arguments into a job, gives the
   job a ticket (the game's own request handle) and puts it in a request queue. The call returns at once.
2. **Worker.** One thread owns the `psnr_client`. It takes jobs from the queue, builds the request body, calls
   `psnr_send` and keeps the returned request id next to the ticket in a pending table.
3. **Poll loop.** The same thread calls `psnr_poll` until it returns 0. A message with `req == 0` is a push. Any other
   message is the reply to the pending request with that id. The worker reads what it needs, copies it into an event,
   and calls `psnr_msg_free`.
4. **Completion queue.** Events go into a second queue.
5. **Dispatch.** The game thread drains the completion queue at a point where the game expects callbacks (once per
   frame, or where the original platform ran its callback pump) and calls the guest callbacks there.

In `adapter.c` these are `rt_call` (step 1), `worker_main` with `send_job`, `on_reply` and `on_push` (steps 2 to 4) and
`rt_dispatch` (step 5). Each callback checks that it runs on the game thread.

A port that already has one networking thread can make that thread the worker. A port that runs everything on one
thread can poll from its frame loop instead, as long as no blocking call (below) runs there.

## The threading model the C client supports

These are the rules the code supports. They come from the header comment of `client/psnr.h` and the code in
`client/psnr.c`.

- **One thread per client at a time.** The library has no locks. Either one thread owns a `psnr_client` for its whole
  life, or you hold your own lock around every call on it.
- **Different clients on different threads are fine, with one exception.** `psnr_connect_error` is per thread: it
  tells the thread that connected about its own last connect, and a connect on another thread does not change it.
  `psnr_discover` may run on several threads at once. The connect policy (`psnr_set_connect_policy`) is one
  process-wide setting with no lock, read by every connect and every relay stream: set it before the first connect and
  do not change it while another thread may connect. `adapter.c` still takes `connect_lock` around its connect; that
  is harmless and no longer needed for `psnr_connect_error`.
- **The helpers that take a `const psnr_client*`** (`psnr_rtt_ms`, `psnr_dead_reason`, `psnr_last_os_error`,
  `psnr_server_addr`, `psnr_probe_packet`, `psnr_punch_packet`, `psnr_relay_wrap`, `psnr_relay_unwrap_from`,
  `psnr_relay_available`, `psnr_pass_hint`, `psnr_stream_connect`, `psnr_stream_accept`) only read the client. Most of
  what they read is set at connect, but `psnr_rtt_ms` and `psnr_dead_reason` read what a reply, a failed send or a
  failed read change, and `psnr_auth` can replace the UDP token that probes, relay datagrams and streams carry. The one-thread
  rule still applies to them: call them on the owner, or under the same lock.
- **Pure functions need no client:** the decoders (`psnr_room_joined_parse`, `psnr_member_parse`, `psnr_room_list_parse`,
  `psnr_ranking_parse`, `psnr_caps_parse`, `psnr_notice_parse` and their `next` functions), `psnr_put*`, `psnr_get*`,
  `psnr_is_control`, `psnr_probe_reply` and `psnr_relay_unwrap`. Call them from any thread on data you own.

Which calls block:

| Call | Can block for | Where to call it |
|---|---|---|
| `psnr_connect` | DNS, the OS's TCP connect timeout, then a fixed 5 s wait for HELLO_ACK | the worker only |
| `psnr_connect_timeout` | DNS, then `timeout_ms` for the TCP connect, the HELLO write and HELLO_ACK together | the worker only |
| `psnr_call`, `psnr_auth`, `psnr_set_compat_key` | the send, then up to `timeout_ms` for the reply | the worker only, for setup |
| `psnr_stream_connect`, `psnr_stream_accept` | `timeout_ms` (a negative value has no deadline) | the worker, or a thread of their own (see [Peer transport](#peer-transport)) |
| `psnr_discover` | about `timeout_ms` | the worker, or a menu thread |
| `psnr_send`, `psnr_heartbeat` | only when the socket will not take data: up to `PSNR_SEND_TIMEOUT_MS` (5 s) per write | the worker |
| `psnr_poll` | its receive path never waits; the heartbeat it sends can wait like `psnr_send` | the worker |
| `psnr_close` | does not wait | the worker |

The [SDK guide](sdk-guide.md#4-blocking-threads-and-errors) has the full table and the reasons.

What polling does:

- `psnr_poll` returns 1 with the next message, 0 when nothing is ready, and -1 once the connection is lost and every
  message already received has been handed out. It stops reading once it has read `PSNR_PUMP_MAX_BYTES` (64 KiB) in a
  call, so a busy server cannot hold the worker in one call. The check comes before each read, so the last read can take
  it past 64 KiB by up to the free space in its buffer.
- **Messages are read only inside `psnr_poll` and `psnr_call`.** Nothing reads in the background. Received messages
  wait in a queue; past `PSNR_MAX_QUEUED_MSGS` (4096) messages or `PSNR_MAX_QUEUED_BYTES` (4 MiB) the connection is
  marked dead with `PSNR_DEAD_QUEUE_FULL`.
- **The heartbeat lives inside `psnr_poll`.** When 20 seconds have passed since the last send, `psnr_poll` sends a
  HEARTBEAT first. The server sends no reply to it, and drops a connection that sends nothing for 90 seconds. So poll at least
  every few seconds, even when the game is idle. The 20-second check uses a monotonic clock (`CLOCK_MONOTONIC`, or
  `GetTickCount64` on Windows), so setting the system clock does not delay or hurry it.
- **`psnr_call` takes only its own reply.** Every other reply and push stays queued for the next `psnr_poll`. Its
  `timeout_ms` starts after the send, and a timeout does not cancel the request: the reply can still arrive later out of
  `psnr_poll`, with a request id you no longer track. Drop such replies. A `timeout_ms` of 0 or less returns after one
  read.
- **The round trip.** Every request sent with `psnr_send` or `psnr_call` (HELLO too) is timed until its reply is read,
  by `psnr_poll` or `psnr_call`. The time until the worker polls is part of it, so poll often. HEARTBEAT has no reply
  and is not timed. `psnr_rtt_ms` is the smallest of the last eight samples from the last 60 seconds, or -1. An adapter
  that sends no request for a minute reports 0xFFFF (unknown) in its heartbeats instead of an old value.
  `psnr_report_rtt(c, 1)` turns the report on; it is off by default.

Who owns what:

- Each `psnr_msg` from `psnr_poll` or `psnr_call` is yours. Free it with `psnr_msg_free`, every time: replies, pushes,
  ERROR replies and late replies. `psnr_msg_free` sets `data` to NULL, so a second call does nothing.
- Pointers from the decoders (blobs, the member cursor) point into the message and die with `psnr_msg_free`. Copy what
  the game keeps. In `adapter.c` the worker copies a room message into the event, frees the message at once, and the
  dispatcher frees the copy after the callback.
- `psnr_close` frees the queued messages and the client. A message you already took is separate memory; free it before
  or after. Do not use the client pointer after `psnr_close`: read `psnr_dead_reason` and `psnr_last_os_error` first.
- Every call that takes a client accepts NULL and returns its failure value (0 from `psnr_send`, -1 from `psnr_poll`
  and `psnr_call`, and so on; `psnr.h` lists them). `psnr_close(NULL)` does nothing.
- Request ids start at 1 and skip 0 when they wrap. They are per client; ids of two clients can be equal.

## Connecting

**Settings.** The C client reads no environment variables and no files: the adapter passes everything to
`psnr_connect_timeout`. Read the settings once, at startup, before the game asks to go online.

- **Server.** Read `PSNR_SERVER` as `host[:port]`, with port 36100 when none is given. That is the form
  [Connecting players](connecting.md) and the desktop app's line for a game use. The client connects over IPv4 only, so
  refuse a bracketed IPv6 address. When `PSNR_SERVER` is not set, stay offline. `psnr_env_server` in `psnr.h` does this.
- **Started by the desktop app.** Play also sets `PSNR_TITLE` (the title ID, when known) and `PSNR_ROOM` (a room number,
  only from a join link). Read them with `psnr_env_title` and `psnr_env_room`: connect with the title, join the room after
  the setup below, and stay in the lobby quietly when the room is unset, invalid or gone. `adapter.c` does this; the
  [SDK guide](sdk-guide.md#started-by-the-desktop-app) has the rules.
- **Name.** The desktop app's line also sets `PS3_NET_ONLINE=1` and `PS3_NP_ONLINE_ID=name`. Those are the names
  ps3recomp's bridge reads. If you want that line to work unchanged, read the name from `PS3_NP_ONLINE_ID`; otherwise use
  your port's own setting. Never fall back to the OS user name: it can be the player's real name. For a name the player
  chooses, use 3 to 16 of `A-Za-z0-9_-`, starting with a letter. `psnr_connect` refuses a name over 16 bytes instead of
  cutting it.
- **Peer port.** Pass the UDP port the game's peer socket is bound to, or 0 when it has none. Each instance on one
  machine needs its own port and its own name.
- **Title.** Pass the title's communication ID, at most 12 bytes, for example `NPWR00001_00`. Rooms and leaderboards are
  kept per ID, and every instance that should meet must send the same one. A game that never had one needs a fixed ID of
  its own; a [title request](title-requests.md) gets it a name on status pages.

**The connect.** On the worker:

1. Take the connect lock, call `psnr_connect_timeout`, read `psnr_connect_error()` if it returned NULL, release the lock.
   DNS is not covered by the timeout; a numeric IPv4 address avoids it. NULL means "no re-psn": tell the game, keep its
   offline path, and retry only when the player asks. `psnr_connect_error()` is a hint: 8 (`PSNR_E_NAME_TAKEN`) means
   another player has the name. Each connect resets it to 0 first, so a failed lookup, a name the client refuses before
   connecting, and a refused or silent TCP connect all leave 0. It is per thread: read it on the thread that connected.
2. The connect sends HELLO and waits for HELLO_ACK. It gives you the user id and the address the server sees. A second
   HELLO with the same name from the same address replaces the older connection: the server closes it. `adapter.c` tests
   exactly this.
3. If the player has a sign-in pass and the server wants one (`psnr_pass_hint`), call `psnr_auth` now, before any other
   request. See [Sign-in passes](api.md#sign-in-passes).
4. Send GET_CAPS with `psnr_call` and read it with `psnr_caps_parse`. An ERROR reply from an old server means "nothing
   reported". Ask for operator notices here if the game can show them (`PSNR_WANT_NOTICE`).
5. If `PSNR_CAP_COMPAT_KEY` is set, call `psnr_set_compat_key` once, before the first room request.
   [Compatibility keys](integrating.md#compatibility-keys) says how to build the key from the build id and mod list.
6. Call `psnr_report_rtt(c, 1)`.

Then tell the game it is online. Steps 3 to 5 block, which is why they run on the worker. `connect_and_setup` in
`adapter.c` does steps 1, 4, 5 and 6.

## Mapping a lobby API to psnr calls

Most lobby APIs have the same few operations. The C client has no request builders: you write each body with
`psnr_put16`, `psnr_put32`, `psnr_put64` and a length-prefixed blob. The layouts are in [api.md](api.md#rooms).

| Game operation | Request | Success reply | Read it with | Notes |
|---|---|---|---|---|
| Create a room | `PSNR_CREATE_ROOM` | ROOM_JOINED | `psnr_room_joined_parse` | The creator is the owner. External, internal and member data are opaque blobs of at most 4096 bytes each. |
| Search rooms | `PSNR_SEARCH_ROOMS` | ROOM_LIST | `psnr_room_list_parse`, `psnr_room_next` | Lists open rooms of the title, oldest first: not full, not invite-only, same compatibility key. One reply holds what fits; ask again with `start` = rooms read so far while fewer than `total` and the last page was not empty. No server-side filters: filter on external data and flags yourself. |
| Join a room | `PSNR_JOIN_ROOM` | ROOM_JOINED | `psnr_room_joined_parse`, `psnr_member_next` | The room can fill or close between search and join. Joining a room you are in returns it again. |
| Leave a room | `PSNR_LEAVE_ROOM` | OK | | The room closes when the last member leaves or disconnects. |
| Set room data or flags | `PSNR_SET_ROOM_DATA` | OK | | Owner only. `which` 0 external, 1 internal, 2 flags (4 bytes). Others get ROOM_DATA. |
| Send a room message | `PSNR_ROOM_MESSAGE` | OK | | `to` 0 is every member but the sender. Others get ROOM_MSG. |
| Kick a member | `PSNR_KICK_MEMBER` | OK | | Owner only. The kicked member gets KICKED and can join again. |
| Invite code | `PSNR_SET_ROOM_ACCESS`, `PSNR_JOIN_BY_CODE`, `PSNR_GET_ROOM_ACCESS` | ROOM_ACCESS, ROOM_JOINED | | An invite-only room is left out of searches. |
| Record a score | `PSNR_RECORD_SCORE` | SCORE_RECORDED | `psnr_get32` (the rank) | The first record on a board sets its order; send the order the game expects. |
| Read rankings | `PSNR_GET_RANKING`, `PSNR_GET_RANKING_BY_ID` | RANKING | `psnr_ranking_parse`, `psnr_rank_next` | `start` is a 1-based rank; at most 100 rows or ids. |
| Room events | pushes MEMBER_JOINED, MEMBER_LEFT, ROOM_DATA, ROOM_MSG, KICKED | | `psnr_member_parse` for MEMBER_JOINED (after the 8-byte room id); the rest by hand | `req` is 0. MEMBER_LEFT carries the owner after the leave: it is the only place an owner change shows. |

Things to keep straight:

- Request ids, room ids, member ids and user ids are different numbers. Keep them in different fields.
- The room, room list and ranking decoders return 0 for another message type, such as an ERROR reply. Check `m->type`
  first anyway, so you can tell an ERROR from a damaged reply.
- A push can arrive before the reply it races with. Apply it to your room state anyway; [the SDK guide](sdk-guide.md#7-server-pushes-and-how-a-client-reads-them)
  has a state struct that follows the pushes.
- There is no owner-change push, no change of your own member data after joining, no search filter and no room state
  without joining. A lobby API that has these needs an answer of its own, or must not claim them.
- `psnr_util.h` in the same folder has a builder for every request above. It uses `psnr_call`, which is right for
  tools and tests; in an adapter, build the same body and send it with `psnr_send`.

For a PS3 title, [Mapping the NP calls](integrating.md#mapping-the-np-calls) gives the same mapping by NP API family and
lists what is [not covered](integrating.md#not-covered).

## Turning server errors into the game's error codes

An ERROR reply is a normal reply: its `u32` code is the first four bytes of `m->data`. Map each code to the closest
error the game already knows. Then add the failures the adapter makes itself, which have no server code.

| Code | Meaning | A typical game error |
|---|---|---|
| 1 `PSNR_E_BAD_REQUEST` | malformed or out of range | invalid argument |
| 2 `PSNR_E_NOT_FOUND` | no such room or code | not found; search again |
| 3 `PSNR_E_ROOM_FULL` | no free place | room full; search again |
| 4 `PSNR_E_NOT_OWNER` | only the owner may | permission |
| 5 `PSNR_E_NOT_IN_ROOM` | not in that room | invalid state; rebuild room state first |
| 6 `PSNR_E_LIMIT` | a limit; for a score request, possibly a store failure | resource limit; choose by request type |
| 7 `PSNR_E_NO_HELLO` | the session is not set up | not connected (an adapter bug or a lost session) |
| 8 `PSNR_E_NAME_TAKEN` | the name is in use | sign-in failed |
| 9 `PSNR_E_NO_RELAY` | the relay is off | transport not available |
| 10 `PSNR_E_PASS` | a pass is refused or needed | not authorized |
| 11 `PSNR_E_INCOMPATIBLE` | the room needs another build or mods | version mismatch; say so, a retry does not help |
| any other | a newer server | a generic error; log the code |

| Local failure | What happened | Tell the game |
|---|---|---|
| No reply by the adapter's own deadline | the outcome is unknown: the server may have applied it | timeout |
| The connection was lost with the request pending | the outcome is unknown | connection lost |
| `psnr_send` returned 0 and `psnr_dead_reason` is `PSNR_DEAD_NONE` | the body was over 65531 bytes; nothing was sent | invalid argument |
| `psnr_send` returned 0 otherwise | the connection is dead | connection lost |
| A reply of the wrong type, or a decoder returned 0 | a damaged or unexpected reply | a generic error |
| The adapter shut down first | never answered | cancelled |

`game_error` in `adapter.c` is the first table; the `GAME_ERR_*` values cover the second. The reasons behind each
category are in [Error codes for a bridge](integrating.md#error-codes-for-a-bridge). Never retry a side-effecting request
(create, join, room data, message, score) on its own after a timeout or a lost connection: check the state first.

## Peer transport

re-psn helps players find each other. The game's own traffic goes between the players' peer sockets, which the adapter
owns. The C client only builds and reads the control packets. In short:

1. **Probe.** After HELLO, send `psnr_probe_packet` to `psnr_server_addr` from the **same UDP socket** that carries
   the game's peer traffic, until a probe reply comes back (`psnr_probe_reply`), and then about every 15 seconds. The
   server then gives other members the address that socket is seen at.
2. **Endpoint exchange.** Each member entry in ROOM_JOINED and MEMBER_JOINED carries `ip` and `p2p_port`: where to send
   that member's traffic. Send a few `psnr_punch_packet` packets there when a peer appears.
3. **Receive.** Check relay datagrams first, with `psnr_relay_unwrap_from` and the source address the socket reports;
   then drop anything `psnr_is_control` matches; deliver the rest to the game as gameplay bytes.
4. **Relay fallback.** With the server's `-relay` on, ROUTE pushes say which peers take streams only through the relay.
   Datagrams go through `psnr_relay_wrap` to the server's UDP address. Streams use `psnr_stream_connect` and, on a
   STREAM_OFFER push, `psnr_stream_accept`. Both block for up to `timeout_ms` and return a blocking socket that the
   adapter owns and closes. The server gives the other side 10 seconds to accept, so a stream connect on the worker
   holds up polling for that long; a thread of its own with your client lock is the other choice.

The details, and the traps, are in [Peer sockets, NAT and relay](integrating.md#peer-sockets-nat-and-relay) and in
chapters [11](sdk-guide.md#11-nat-traversal-from-the-developer-side) and [12](sdk-guide.md#12-the-relay) of the SDK
guide. `adapter.c` passes peer port 0 and ignores ROUTE, STREAM_OFFER and PEER_KEY pushes; a real adapter handles
them in `on_push`.

## Disconnects and shutdown

The client never reconnects by itself. When `psnr_poll` returns -1:

1. Read `psnr_dead_reason(c)` (and `psnr_last_os_error(c)` for `PSNR_DEAD_IO_ERROR`) before anything else.
2. Answer every pending request with "connection lost". Their outcome is unknown.
3. Call `psnr_close(c)` and forget room ids, member ids and request ids: the server removed the membership.
4. Tell the game it is offline. In `adapter.c` this is the `EV_DISCONNECTED` event; guest calls made after it get
   `GAME_ERR_CONNECTION` at once.
5. Reconnect only when the game or the player asks, with `psnr_connect_timeout` and a fresh setup, then rebuild rooms
   from the replies you get.

[When the connection drops](integrating.md#when-the-connection-drops) explains each `PSNR_DEAD_*` reason.

For shutdown, stop the worker first, then let it answer what is left: every pending and queued request gets "cancelled",
and it closes the client. Then drain the completion queue once more on the game thread, so no guest callback is lost or
runs late from another thread. `rt_stop` in `adapter.c` does this, and its self-test checks that a call still queued at
shutdown is answered. Leaving rooms first is polite but not needed: closing the connection removes the player from them.

On POSIX, a write to a connection the server has closed can raise SIGPIPE: ignore it in the process, as `adapter.c`
does. On Windows, the client calls `WSAStartup` and never `WSACleanup`.

## What to test before claiming a title works

Start with the [acceptance checks](integrating.md#acceptance-checks-before-claiming-a-title-works): the native client on
loopback, two title instances with real rooms and callbacks, the game's own peer traffic, two machines and real network
cases, and failure handling. Report results with the [test levels in title requests](title-requests.md#what-tested-means).

For the adapter itself, also check:

- Every guest callback runs on the thread the game expects, never on the worker.
- Every message from `psnr_poll` is freed, including late replies and pushes the game ignores. A leak checker finds
  the misses.
- An idle connection stays up for more than 90 seconds.
- A server that is down at startup, a name that is taken, a takeover by a second instance with the same name, and a
  server restart while in a room.
- Shutdown with requests still in flight answers them all.
- A thread checker (for example ThreadSanitizer) finds no race between the worker and the game thread.

## Other languages

Two routes, and neither has a tested sample here:

- **A foreign-function interface over `psnr.h`.** `psnr_client` is opaque, so the FFI only passes its pointer.
  `psnr_msg`, `psnr_cursor`, `psnr_room_joined`, `psnr_member`, `psnr_room`, `psnr_rank`, `psnr_caps`, `psnr_notice` and
  `psnr_found` are plain structs that the FFI must lay out as the C compiler does. Stream sockets come back as `int64_t`
  (a `SOCKET` on Windows). `psnr_put*` and `psnr_get*` are `static inline` and are not exported from the library, so
  write them again in your language. The threading rules above still hold: the FFI does not make the client thread-safe.
- **A separate implementation of the wire protocol.** [api.md](api.md) explains it and [protocol.md](protocol.md) has
  the exact bytes. Test it against a real server, as the repository's Python client
  (`client/python/psnr_client.py`) is tested by `client/python/test_psnr_client.py`.

The desktop app's Go client is internal to the app module and cannot be imported.

## Run the example

From the repository root, with a server running on loopback (`go run ./server -addr 127.0.0.1:36100 -http "" -db off`):

```sh
cc -std=gnu11 -Wall -Wextra -pedantic -pthread -Iclient client/psnr.c client/examples/guide/adapter.c -o /tmp/re-psn-adapter
PSNR_SERVER=127.0.0.1:36100 /tmp/re-psn-adapter
```

It starts five adapters in one process. Three connect. Two of them create, search and join a room, send a room message,
record a score and get "not found" for a room that does not exist; the third connects with the second one's name and so
takes over its connection. One fails to connect because its name is too long. The last connects to a listener that never
answers HELLO; while its worker waits there, the game queues a call and stops the adapter, and the call is answered with
the shutdown error. The last line is `adapter ok`. With `PSNR_ROOM` set, the first adapter joins that room right after
connecting (and, being a self-test, leaves it again); a room that does not exist prints a line and changes nothing. The
self-test expects a server with no other rooms of its title. The repository's check runs the same program, with
`PSNR_TITLE` and a missing `PSNR_ROOM` set:

```sh
go test -count=1 -run '^TestGuideExamplesMatchTheGuideAndBuild$' ./server
```
