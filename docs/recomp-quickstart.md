# Add re-psn to a ps3recomp port

A one-page start for a developer whose game is a [ps3recomp](https://github.com/sp00nznet/ps3recomp) port. ps3recomp
already contains the bridge from its NP modules to re-psn and a copy of re-psn's C client; your port mostly has to start
it with the right settings. Everything about ps3recomp below was read from its source at commit
[`e85647a3`](https://github.com/sp00nznet/ps3recomp/tree/e85647a3) (2026-11-22). That is source reading, not a game run:
check your own revision, because later ones can differ. For other runtimes and direct use of the C client, see
[Integrating re-psn into a recompiled game](integrating.md).

## What you get, and what is not covered

You get Matching2 rooms (search, create, join, leave, kick, room data, room messages), Score leaderboards, the other
players' addresses for the game's own peer sockets, UDP hole punching and, when the server runs with `-relay`, a relay
for players who cannot reach each other. The game's own traffic goes between players over its P2P sockets.

Not covered: friends, presence and invites (sceNpBasic), PSN tickets or any proof of identity, voice audio, durable scores
(a server restart empties them), and a publisher's own servers. A room join does not show that the game's peer traffic
works. The full list is in [integrating.md](integrating.md#not-covered).

## Requirements

- A ps3recomp revision that has the network bridge: `libs/network/np_psnr.c` and the client copy in
  `libs/network/psnr/`, with [ps3recomp#200](https://github.com/sp00nznet/ps3recomp/pull/200) merged.
- A re-psn server: a [release](https://github.com/undecuple/re-psn/releases) or a build from this repository.
- Nothing else from this repository. ps3recomp's CMake already compiles its own `psnr.c`; **do not link a second
  `psnr.c`**, or the two copies' symbols clash.

The copy in ps3recomp at `e85647a3` is an old one: it matches this repository's client at commit `d392098` (before
v0.2.0), with one change to the send flags. It has no `psnr_relay_unwrap_from`, `psnr_connect_timeout`, `psnr_auth`,
`psnr_report_rtt` or GET_CAPS parsing. The protocol it speaks is still accepted by current servers (HELLO has not changed),
but this pairing has not been run here. Updating that copy is a change in ps3recomp, not in your port.

## Build

There is no re-psn switch to turn on. ps3recomp's `CMakeLists.txt` collects `libs/network/*.c` recursively, so the bridge
and the client copy are in the `ps3recomp_runtime` library, and on Windows it links `ws2_32`.

| Platform | Compiler | Notes |
|---|---|---|
| Linux | GCC or Clang | ps3recomp builds C as C17 with CMake's default compiler extensions (gnu17). If you compile `psnr.c` yourself, use a gnu mode (`-std=gnu11` or later); strict `-std=c11` does not compile it ([sdk.md](sdk.md#c-client-build-and-install)). |
| Windows | clang-cl, or MSVC `cl` for the runtime library | Through ps3recomp's CMake (its `docs/BUILDING.md` says lifted game code needs clang-cl). Winsock comes from `ws2_32`, which the runtime target already links. |

## Launcher glue

The runtime reads its online settings from the environment, and the first read is kept: `cellNetCtl` caches
`PS3_NET_ONLINE`, and ps3recomp's Windows test runner caches every `getenv`. So settle the settings **first thing in
`main()`**, before the runtime or any module calls `getenv`. ps3recomp's boot test runner (`runtime/ppu/tests/boot_main.cpp`)
parses `--psnr` and `--username` and calls `np_psnr_setup`; the project template (`templates/project/main.cpp`) does not,
so a port started from the template adds it:

```c
#include <ctype.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* libs/network/np_psnr.c; from C++ declare it extern "C". */
void np_psnr_setup(const char* username, const char* server);

/* Your port's own reader for its repsn.ini ([repsn] server, name, p2p_port);
 * it leaves a value untouched when the key is missing. */
int read_repsn_ini(const char* path, char* server, size_t server_len,
                   char* name, size_t name_len, char* p2p, size_t p2p_len);

static void set_env(const char* k, const char* v)
{
#ifdef _WIN32
    _putenv_s(k, v);                      /* "" removes the variable */
#else
    if (*v) setenv(k, v, 1); else unsetenv(k);
#endif
}

/* 3-16 of A-Za-z0-9 _ -, starting with a letter. */
static int valid_name(const char* s)
{
    size_t n = strlen(s);
    if (n < 3 || n > 16 || !isalpha((unsigned char)s[0])) return 0;
    for (; *s; s++)
        if (!isalnum((unsigned char)*s) && *s != '_' && *s != '-') return 0;
    return 1;
}

/* First thing in main(), before anything calls getenv. */
static void online_setup(int argc, char** argv)
{
    static char server[256], name[64], p2p[8];
    read_repsn_ini("repsn.ini", server, sizeof server, name, sizeof name, p2p, sizeof p2p);
    for (int i = 1; i + 1 < argc; i++) {  /* the command line wins */
        if (!strcmp(argv[i], "--psnr")) snprintf(server, sizeof server, "%s", argv[++i]);
        else if (!strcmp(argv[i], "--username")) snprintf(name, sizeof name, "%s", argv[++i]);
    }
    if (*server && !valid_name(name)) {   /* never fall back to the OS user name */
        fprintf(stderr, "online: set a name (3-16 letters, digits, _ or -, "
                        "starting with a letter); staying offline\n");
        set_env("PS3_NP_ONLINE_ID", "");
        *server = '\0';
    }
    if (!*server) {                       /* offline: clear inherited settings */
        set_env("PS3_NET_ONLINE", "");
        set_env("PSNR_SERVER", "");
        return;
    }
    if (*p2p) set_env("PS3_NET_P2P_PORT", p2p);   /* each instance on one machine needs its own */
    np_psnr_setup(name, server);
}
```

Never default the name to the OS user name: it can be the player's real name. The stock bridge does exactly that when it
goes online without a valid name (`np_psnr_setup` in `libs/network/np_psnr.c` falls back to `USER` or `USERNAME`). So the
glue above goes online only when your port's own settings or command line give both a server and a valid name. With no
server, or with an invalid name, it removes `PS3_NET_ONLINE` and `PSNR_SERVER` from the environment (and, for an invalid
name, `PS3_NP_ONLINE_ID`), so values inherited from the shell cannot take the game online. Ask the player for a name in
the game's own menu.

| `repsn.ini` key (your port's file) | Passed on as | Read by |
|---|---|---|
| `server` | `--psnr host[:port]`, or `PS3_NET_ONLINE=1` plus `PSNR_SERVER` | `np_psnr_setup` sets both; `np_psnr_enabled` and `np_psnr_connect` read them. Port 36100 by default. |
| `name` | `--username NAME`, or `PS3_NP_ONLINE_ID` | `np_psnr_setup`; the name also derives the instance's OpenPSID and MAC, so two instances need two names |
| `p2p_port` | `PS3_NET_P2P_PORT` (no flag) | `np_psnr_p2p_port`; `sys_net` binds the title's P2P sockets on it. Default 3658. |
| `comm_id` | nothing | Not a setting. The bridge takes it from the game's own `sceNpMatching2CreateContext` or `sceNpScoreCreateTitleCtx` call. |
| `report_rtt` | nothing | Not used: the stock bridge never reports round trips (its client copy has no `psnr_report_rtt`). |

The file name and keys are your port's choice; re-psn's C client and ps3recomp read no ini file. The desktop app's own
`re-psn.ini` is a different file and no game reads it.

## Title identity

The communication ID (`comm_id`) names the title to the server: rooms and leaderboards are kept per ID, so two titles never
see each other's. Run the game once with online settings and look for this line in its output:

```text
[sceNpMatching2] CreateContext(NPWR00001_00) -> 1
```

The text in brackets is the ID, formatted by the bridge as nine characters, `_` and two digits. A game that uses only
leaderboards prints no such line; the ID it gives `sceNpScoreCreateTitleCtx` appears in brackets in the
`[psnr] connected to ...` line instead. The bridge connects once per process, with the ID of the first context that starts, so a second ID in the same
process uses the first one's connection. It is the ID from the game, not a disc or product code, and every instance that should meet must send the same one. Then:

- Nothing is needed for rooms and scores to work: the server accepts any non-empty ID of up to 12 bytes.
- To have the title named on server status pages, open a [title request](title-requests.md) with the ID and where you read it.
- If the title sends no traffic between players, a host can list its ID in `-no-peer-titles`; with
  [`-title-rules`](running.md) a host can turn off peer traffic or the relay, or limit rooms, for that ID alone.

## Run locally

Start a server on one machine. With a release (Linux):

```sh
./re-psn -addr 127.0.0.1:36100 -v
```

On Windows, from the unpacked `.zip`:

```bat
re-psn.exe -addr 127.0.0.1:36100 -v
```

From a checkout instead: `go run ./server -addr 127.0.0.1:36100 -v`. `-v` (the same as `-log-level debug`) adds room events
to the log. For a second machine, leave out `-addr` (the default listens on every interface) and open the ports on the
server machine: TCP and UDP 36100 ([firewall rules](running.md#firewall)). Each player's machine also needs its P2P port
(default 3658, TCP and UDP) open, for example `sudo ufw allow 3658` on Linux, or allow the game when Windows asks.

Then two game instances, each with its own name and P2P port. Use your port's own executable and arguments:

```sh
PS3_NET_P2P_PORT=3658 ./your-port --psnr 127.0.0.1 --username DevOne
PS3_NET_P2P_PORT=3659 ./your-port --psnr 127.0.0.1 --username DevTwo
```

In PowerShell, set `$env:PS3_NET_P2P_PORT = '3658'` before starting the first one, and `'3659'` in the second window.
A port that has no glue of its own (no `repsn.ini` and no flags) takes the same settings from the environment; the glue
above removes them when its own settings name no server:

```sh
PS3_NET_ONLINE=1 PSNR_SERVER=127.0.0.1:36100 PS3_NP_ONLINE_ID=DevOne PS3_NET_P2P_PORT=3658 ./your-port
```

Expected lines on the first instance (numbers, addresses, room size and the exact order vary):

```text
[psnr] player "DevOne"
[sceNpMatching2] Init (online via psnr)
[sceNpMatching2] CreateContext(NPWR00001_00) -> 1
[psnr] connected to 127.0.0.1:36100 as "DevOne" (NPWR00001_00), user 1, seen from 127.0.0.1, p2p port 3658
[psnr] P2P socket seen at 127.0.0.1:3658
[sceNpMatching2] created room 1 as member 1 (1/4)
```

The second instance prints `joined room 1 as member 2` instead of `created`. On the server (times and client numbers vary):

```text
time=2026-11-06T01:44:25.540Z level=INFO msg=hello client=1 comm_id=NPWR00001_00 online_id=DevOne addr=127.0.0.1 p2p_port=3658
time=2026-11-06T01:44:25.540Z level=DEBUG msg="P2P socket seen" client=1 addr=127.0.0.1:3658 local=127.0.0.1
time=2026-11-06T01:44:25.561Z level=DEBUG msg="room created" room=1 online_id=DevOne comm_id=NPWR00001_00 max=4
time=2026-11-06T01:44:26.551Z level=INFO msg=hello client=2 comm_id=NPWR00001_00 online_id=DevTwo addr=127.0.0.1 p2p_port=3659
time=2026-11-06T01:44:26.771Z level=DEBUG msg="room joined" room=1 online_id=DevTwo member=2
```

`could not reach 127.0.0.1:36100 -- NP stays offline` means the server was not up when the game started a context: start
the server first and restart the game. `another player there is already "DevOne"` means the name is taken from another
address. ps3recomp's `docs/ONLINE.md` lists the other runtime variables, such as `PS3_NET_TRACE` and
`PS3_NP_SIGNALING_DELAY_MS`.

## What the bridge maps

Summarised from ps3recomp's `docs/ONLINE.md`, "What is implemented", at `e85647a3`:

| Module | In the stock bridge |
|---|---|
| sceNpMatching2 | Contexts; rooms on re-psn: search, create/join, leave, kick, room data, room messages. One server and one world, answered locally. Callbacks come from `cellSysutilCheckCallback`. |
| sceNpScore | Title and transaction contexts; record score, ranking by range and by NP ID, sync and async, on re-psn leaderboards. |
| sceNp manager | Reports ONLINE when re-psn is set; a ticket request fails at once (re-psn issues none). |
| sys_net | P2P sockets become plain UDP and TCP on `PS3_NET_P2P_PORT`. |
| sceNpLookup, cellSysutilAvc2 | Answered locally; voice carries no audio. |

The bridge's Matching2 module maps server errors 2, 3 and 4 (not found, room full, not owner) to their Matching2
errors, a dropped connection to not connected, and every other error to a bad request. The recommended mapping for each code is in
[Error codes for a bridge](integrating.md#error-codes-for-a-bridge).

## Details that catch people out

- The bridge checks whether variables are present, not their values: `PS3_NET_ONLINE=0` still goes online when
  `PSNR_SERVER` is set, and `PS3_NET_TRACE=0` still turns tracing on. Remove a variable to turn it off.
- `PSNR_SERVER` is a host name or IPv4 address with an optional `:port`, not a URL. The client uses IPv4 only. The port
  numbers are not range-checked for you.
- The NP manager reports ONLINE as soon as the settings are there, before any connection. Look for the
  `[psnr] connected to` line instead.
- Replies and pushes become guest callbacks inside `np_psnr_pump`, which `cellSysutilCheckCallback` calls (and Score's
  poll and wait calls), so they arrive on the thread the title polls from. Keep it that way: do not call guest callbacks
  from a thread of your own.
- re-psn's invite codes (SET_ROOM_ACCESS, JOIN_BY_CODE) have no Matching2 mapping in the bridge, and NP room passwords or
  flags do not become invite codes.

## Known limits of the stock bridge

These are in ps3recomp's bridge (`libs/network/np_psnr.c` and its client copy), not in the re-psn server; fixing them is
a ps3recomp change.

- **One connection attempt per process, and it blocks.** The first context start connects on the game's thread: name
  lookup and TCP connect have no timeout of their own, and the HELLO reply wait is 5 seconds. If it fails, NP stays
  offline until the game is restarted.
- **No reconnect.** When the connection drops, pending requests fail and the bridge stays offline for the rest of the run.
- **8 peers.** The punch and relay table holds 8 peers and entries are never freed, so after 8 different players in one
  run, new peers get no hole punching and no relay. A re-psn room can hold up to 255 members.
- **No source check on relay datagrams.** The bridge unwraps any relay-shaped datagram, whatever address it came from, so a
  room member can send one that looks like it came from another member. Current re-psn clients check the source with
  `psnr_relay_unwrap_from` ([integrating.md](integrating.md#peer-sockets-nat-and-relay)).
- **No capabilities, sign-in passes or round trips.** The client copy sends no GET_CAPS, AUTH or round-trip report. A server
  run with `-require-pass connect` answers the bridge's requests with error 10, and `-require-pass relay` refuses its
  relay use.

## Before you claim it works

Follow the [acceptance checks](integrating.md#acceptance-checks-before-claiming-a-title-works): two instances with real
rooms and callbacks, the game's own peer payloads, two machines and network cases, and failure handling. Report results
with the [test levels in title requests](title-requests.md#what-tested-means); a run on one machine is not a network test.
The [NAT lab](../lab/README.md) reproduces routers in Docker for the transport, not for a game.

## Licences and credits

re-psn is under the MIT licence in [LICENSE](../LICENSE), which carries two copyright lines: the original psnr author's
and re-psn's. Keep both lines with any copy of re-psn's files, including a client copy inside a port, and keep the credits
in [NOTICE.md](../NOTICE.md). ps3recomp has its own licence and credits in its repository.
