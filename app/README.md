# re-psn desktop app

The optional Windows/Linux client opens a private local browser interface for Play, Host or Both, local trophy
management and authenticated friends. Games connect directly to the standalone server without this app, a local
profile or a relay account. Local trophies need no relay registration.

Run `re-psn-app` or `re-psn-app ui`. The interface uses the dark palette, local monospace fonts and double framing
of [undecuple/me](https://undecuple.github.io/me/), with accessible controls and Light/System appearance options.
The advanced terminal interface remains available as `re-psn-app tui`.

This page describes the current source. Previously published app archives can predate these screens and the paired
host component. See the [client guide](../docs/client-ui.md) for normal operation and platform qualifications.

## Contents

- [What is here](#what-is-here)
- [Play, Host and Both](#play-host-and-both)
- [Profiles, trophies and friends](#profiles-trophies-and-friends)
- [Build and test](#build-and-test)
- [The terminal UI](#the-terminal-ui)
- [Optional native HTTP status](#optional-native-http-status)
- [Starting from the desktop](#starting-from-the-desktop)
- [Add-server links](#add-server-links)
- [Join links](#join-links)
- [The check command](#the-check-command)
- [Saved servers file](#saved-servers-file)
- [Games file](#games-file)
- [Settings file](#settings-file)
- [Dependencies](#dependencies)
- [What the client does not do yet](#what-the-client-does-not-do-yet)

## What is here

The app is its own Go 1.26 module, `github.com/undecuple/re-psn/app`. The game server's module stays standard-library only.

| Path | Purpose |
|---|---|
| `internal/webui/` | Embedded HTML/CSS/JavaScript and authenticated local actions; no frontend build or dependency |
| `internal/desktop/` | Browser dispatch through a private temporary HTML launch file; advanced Linux terminal launch |
| `internal/host/` | Explicit lifecycle control of this app's own server child |
| `internal/appinstance/` | Per-settings ownership and authenticated reopening of a running UI |
| `internal/addlink/` | Checks `re-psn://add` and `re-psn://join` links before they fill in the Add server form or preselect Play |
| `internal/client/` | The game protocol client and real-server conformance tests |
| `internal/config/` | Per-user INI settings that preserve unknown keys/comments |
| `internal/tui/` | Bubble Tea terminal views and shared profile session |
| `framework/` | Exported profile/trophy store, scoped local game broker, encrypted backups and mTLS friend service/client |
| `integration/` | Generated-data native SDK and two-host authenticated friendship scenarios |
| `shell/` | Tauri window program (`re-psn-window`) |
| `share/` | Desktop entry and icons |
| `internal/servers/` | Saved-servers list (`servers.json`) |
| `internal/games/` | Games list (`games.json`) and last-started game per title (`games-last.json`) |
| `internal/history/` | Check history (`check-history.json`) |
| `cmd/re-psn-app/` | Browser app, terminal interface and CLI commands |

## Play, Host and Both

| Workspace | Working actions |
|---|---|
| **Play / connect** | Save a remote game target, explicitly check it, view public snapshots and use optional Profile/Trophies/Friends. A check is not a live game session or game configuration adapter. The Play page can also search the local network: after one confirmation the app broadcasts a discovery message to this computer's subnets, lists the servers that answer (up to 16, with the name, player count and version each reports) and fills the Game server box when you press Use. The list is kept in memory only; nothing is saved and the server you chose is not contacted until you press Save & check server. **Run connection doctor** checks the saved game server step by step (name, TCP game port, UDP probe, the address the server sees, whether the router kept the UDP port, and whether the server relays) and gives plain advice and a report to copy; see [client-ui.md](../docs/client-ui.md#connection-doctor). |
| **Host** | Configure a local literal IP/port and explicitly start/stop the owned server component. No player name or profile is required. While it runs, the page lists this computer's addresses with the port, labelled by kind, for friends to try. The list is a guess read from the network interfaces and nothing is contacted; a loopback bind is flagged as reachable only from this computer. A Host status panel reads the owned host's own status page when you press Refresh status: players, rooms, uptime, limits and refusals, with "not reported" for anything an older host does not send. |
| **Both** | Keep the remote Play target and local host independent. An explicit button can copy the local host address into the Play target. |

Choosing a role or saving settings starts no server, broker or registration. Closing a browser tab leaves the controller
and its owned host running; launch the app again to reopen it. Stop owned host affects only that child. Stop app or
process termination revokes its game grants and stops its owned host. Independently started servers remain untouched.
Switching from active hosting to Play requires confirmation to stop the owned host.

App archives built from this source include `re-psn-host` (`.exe` on Windows) beside the app. Keep them together.
App installation preserves a separately installed `re-psn` server. New app installers refuse incomplete/older app
archives without the host member. Stop the app and host before updating: two or three executable replacements (app, host, optional window) are not
crash-atomic, although reported replacement failures trigger best-effort rollback. See [client updates](../docs/client-ui.md#install-and-update).

## Profiles, trophies and friends

Use Profile & backup to explicitly create a local identity or restore into an empty profile. In Trophies, choose a
developer catalog file, review/approve it and enable game reporting for its title. Give the resulting private descriptor
path to the recomp's SDK adapter; never share the descriptor contents. Revoke reporting explicitly or stop the app.
Reports and first local receipt times persist; they do not verify achievements and are not uploaded.

In Settings, select a friend companion's HTTPS origin and optional trusted CA file. Saving these settings contacts
nothing. Friends offers explicit registration, refresh and request/accept/decline/cancel/remove/block/unblock.
Snapshots are labeled cached with a timestamp; online presence is not provided. Each host independently owns
registration and friendship consent. Reusing a public identity at multiple hosts makes those registrations linkable.

The browser also downloads encrypted backups and restores an encrypted backup only when no profile exists at the
selected location. CLI commands remain available for automation and a different private profile directory. From the repository root:

```sh
re-psn-app profile create --dir /private/player-profile --name 'Player'
re-psn-app trophies install --dir /private/player-profile --input client/examples/app_trophies.json
re-psn-app ui --profile-dir /private/player-profile
```

An open writer is exclusive: use the running app's actions, or stop that session before a separate mutating CLI
command. Read-only snapshots remain available. The [framework guide](../docs/app-framework.md) preserves the full
C/C++ SDK, broker protocol, TLS companion/allowlist and recovery instructions.

## Build and test

Go 1.26 or newer for the app; the server retains its own minimum in the root `go.mod`. From the repository root:

```sh
go build -o re-psn-host ./server
(cd app && go build -mod=readonly -o ../re-psn-app ./cmd/re-psn-app)
./re-psn-app
```

For a Windows browser build, use `re-psn-host.exe` beside `re-psn-app.exe`; the release builder applies
`-ldflags "-H=windowsgui"` to the app so normal launch does not open a console. A console build is useful for
interactive terminal development. `ui --server-binary PATH` can explicitly select a trusted compatible component;
the page cannot choose the owned server's program or its arguments. The only program the page can have the app start
is a saved game's, and that program and its arguments are set only by you in the Games panel; a link, a server, a
status page or a watched feed cannot set them (see [Play](#play)).

```sh
cd app
go vet ./...
go test -race ./...
```

The conformance tests build and drive the real standalone server. Required Host lifecycle tests fail if their owned
server build fails. The older protocol conformance tests retain their documented optional-tool skip behavior.
No browser automation or actual game is implied by the package test command.

## The terminal UI

```sh
re-psn-app tui
re-psn-app --profile-dir /private/player-profile  # advanced profile terminal screens
```

The TUI needs a usable terminal on stdin/stdout; Linux can open a supported terminal when needed. Packaged Windows
uses a GUI subsystem for normal browser launch; interactive terminal use may need a console build and is not native
Windows desktop evidence.

The chooser distinguishes Play, Host and Both. Host skips the player name/remote target and asks for a local bind;
Both stores that bind separately. Menus include Overview, Rooms, Leaderboards, Settings, Help, Profile, Trophies,
Friends and Host, with role-appropriate entries. Below 70 columns, menu and content are shown separately.

Use arrows or `j`/`k`, Enter and Esc; `r` refreshes, `s` saves Settings, `t` selects dark/light, `q` or Ctrl+C quits.
Host uses `s`, then `y` to confirm start, and `x` to stop. Quitting this terminal controller stops its owned host.
Trophies uses `g` to grant and `v` to revoke; Friends uses `e` to register, `f` to request, `a` to accept,
`d` to decline/cancel, `u` to remove and `b`/`x` to block/unblock. Friends and catalog/backup automation are also in the CLI.

The Rooms/Leaderboards protocol view uses a throwaway name and closes after each fetch. It does not join a game.
In the browser interface, a protocol check with no title ID lists no rooms (it stops after hello), and the Play page
says so; only a status URL also reports a count of unlisted rooms.
`f` in Settings, or Ctrl+F while entering a server, performs an explicit bounded LAN search; it does not cross subnets.
No server is shipped as a preset. The terminal respects `NO_COLOR`; the browser supports Dark, Light and System, and
custom colours for each mode (see [Colours](../docs/client-ui.md#colours)).

## Optional native HTTP status

The app backend and terminal interface can fetch a server's existing `/api/stats` directly. The listener must already
be enabled; selecting its URL starts no remote service. These reader credentials grant no hosting authority.

```ini
[server]
server = 127.0.0.1:36100
status_url = http://127.0.0.1:36101
status_token_file = /path/to/status-token
```

A token file is optional when the server needs none. It is a bounded regular file, up to 4096 bytes, read on refresh;
empty, oversized or control-containing values are refused. The backend sends the token only in an Authorization
header. Use HTTPS for remote token-bearing requests. URLs cannot contain credentials/query/fragment; redirects
and environment HTTP proxies are disabled. A base path is supported: `/status` becomes `/status/api/stats`.

HTTP has a two-second deadline within the five-second refresh budget. On failure the backend can use the game
protocol within the remaining budget and labels the fallback. A successful HTTP refresh opens no game connection.
Public room/member/age and board leader summaries are read-only; invite-only rooms remain counted without names.

### Server tab

The advanced terminal Server tab shows version, uptime, relay state, limits, refusals/drop counters and relay payload
rate from successive snapshots. Missing fields are labeled unavailable rather than zero; restart detection resets
rate comparisons. Status responses are bounded to 4 MiB, 32 KiB headers and 5000 rooms/boards; text is displayed safely
and large integers preserve precision. Browser Host control remains a separate local capability, not a status page action.

## Starting from the desktop

Normal launch opens an app-owned interface on literal 127.0.0.1 at an ephemeral port. The OS dispatcher receives a
private temporary HTML file, not an authentication secret in process arguments. It redirects to a one-use bootstrap
link valid for one minute; frontend code removes the fragment and exchanges it for a separate in-memory/sessionStorage
API capability. Launch-document cleanup is scheduled after 90 seconds. An interrupted/short-lived launcher can leave
an expired private document; it cannot reuse an already spent/expired bootstrap. Unix creation modes do not prove a
Windows private ACL: use a private per-user location.

Starting the app again with the same settings reopens the existing controller through an authenticated local
exchange; it does not duplicate or stop the owned host. Explicit conflicting profile/server selections are refused.
Shutdown checks the current locator against its last published file identity before removing it. Windows captures
that identity from the open publication file, including after republishing.
The browser interface loads no remote fonts/scripts/assets. Its appearance follows [undecuple/me](https://undecuple.github.io/me/).

For trusted local automation without opening the browser:

```sh
re-psn-app ui --no-open --url-file /private/new-launch-link.txt
```

The output file must be new and contains a short-lived private launch link. Protect it; ordinary diagnostics print
only the token-free loopback base. `--window` (with `--no-open` and `--url-file`) is for `re-psn-window`: the file then
holds a window key on a second line, and an app started that way takes actions only with a window key. [Client UI](../docs/client-ui.md) covers reopen, shutdown and troubleshooting.

## Add-server links

A website can offer a link that adds a server to your Saved servers:

```text
re-psn://add?server=play.example.org&port=36100&name=Friends
```

Clicking it starts the app, or the one already running, with the **Add server** form on Play filled in and focused. In a
Host only workspace, or on first run before you choose a workspace, the app only says that Saved servers are on the Play
page; choose Play or Both and open the link again. No server or setting is saved, and nothing contacts the link's
server, until you press **Add server**. Starting the app still does its usual refresh of the servers you chose to watch.
**Cancel** clears the form. The same works from a
terminal:

```sh
re-psn-app open-url 're-psn://add?server=play.example.org'
re-psn-app 're-psn://add?server=play.example.org'     # the link as the only argument, as a desktop handler passes it
```

A link is untrusted text from any web page, so the app reads it strictly and refuses anything else. A refused link opens
the app with a note that a link was refused; the note never shows the link's text, nothing is saved, nothing contacts the link's server, and the
reason is written to standard error for a terminal. These are the rules:

- `add` and `join` ([Join links](#join-links)) are the only actions. There is no link that connects, checks a server,
  starts a game, sets a game's program or arguments, or changes a setting.
- `server` (required) is a host name of letters, digits, dots and hyphens (at most 253 characters, 63 per label) whose
  last label starts with a letter, or an IPv4 or IPv6 address. No user name, path, port inside it, odd address forms such
  as `127.1` or `0x7f000001`, labels in hex or octal form. Percent-encoding is decoded first and the decoded value must follow the same rules.
- `port` (optional, default 36100) is a number from 1 to 65535. `name` (optional) is up to 64 printable characters; without
  it the form uses the host. No other settings, repeated settings, fragments or paths are accepted, and the whole link is at
  most 2048 bytes.

When the app is already running, the link goes to it over the same authenticated reopen exchange as a second launch: the
request proof covers the link, the running app checks it again, and only the page opened by that new one-use launch link
gets it. It is never stored.

**Registering the link handler.** `install.sh --app` writes `~/.local/share/applications/re-psn.desktop` with
`MimeType=x-scheme-handler/re-psn;` and `Exec="…/re-psn-app" %u`
([`share/applications/re-psn.desktop`](share/applications/re-psn.desktop) is the same entry for packagers). If a browser
does not offer to open the link, make the app the handler once:

```sh
xdg-mime default re-psn.desktop x-scheme-handler/re-psn
```

`install.ps1 -App` registers `HKCU\Software\Classes\re-psn` for the current user: `URL Protocol`, and
`shell\open\command` set to `"…\re-psn-app.exe" open-url "%1"`.

**Turning links off.** On Linux, install with `--no-links` (the desktop entry then has no `MimeType` line and passes no link to the app), or delete
`~/.local/share/applications/re-psn.desktop`, and remove any `x-scheme-handler/re-psn` line from
`~/.config/mimeapps.list`. On Windows, install with `-NoLinks`, which removes the key, or run
`Remove-Item -Recurse HKCU:\Software\Classes\re-psn`. The handler is the same for join links; game ports never register
one of their own.

## Join links

A website that lists rooms can offer a link per room that opens the app ready to join it:

```text
re-psn://join?server=play.example.org:36100&title=NPWR00860_00&room=42
```

Clicking it starts the app, or the one already running, on Play with:

- the **Game server** box set to that address. If it is one of your saved servers, its status URL is filled in too and the
  note names it; if not, the note says it is not in your saved servers and **Fill in Add server** fills in the Add server
  form (the same step as an [add link](#add-server-links)), which you then save with **Add server**;
- **Title communication ID** (under Protocol filters, opened) set to the title;
- the Public rooms table set to show only the room with exactly that ID, once a check of the link's server that finished
  after the link has listed rooms. Until then the table shows no rows and says "Room N will be shown after Save & check
  server", so the previous server's rooms are never shown as the link's. Then a "Showing room N from a link" line has
  **Show all rooms** to go back to every room. The typed **Filter by game or room** box is left as it was;
- a **Join a room from a link** panel that says what the link asks for and from which server, shows the room ID with
  **Copy room ID**, and **Dismiss**. Dismiss closes the panel, clears the room and puts the Game server, status URL and
  title boxes back to your saved settings (the title to what it held before the link), so a later Enter cannot save or
  check the link's server. A new link replaces the room and the panel.

No server or setting is saved, and nothing contacts the link's server, until you press a button. Starting the app still
does its usual refresh of the servers you chose to watch. **Save & check server** is
the existing Play button: it saves the address as your Play target and asks the server for its rooms for that title. The
panel follows what you do: once the server is in your saved servers it drops **Fill in Add server**, and once you have
saved or checked it no longer says that nothing was saved. While the Play boxes hold unsaved edits, such as the ones a link
fills in, **Run connection doctor** waits, because it checks the saved game server. A link never starts anything.
When a game in your [Games](#games-file) list has the link's title ID and a program, the panel shows **Play** with that game
(a list to choose from when several have it, with the one you last started for that title chosen first) and says in full what Play starts: the program path, its arguments and the
values it is given (see [Play](#play)). Play uses the link's server only once you saved it with **Fill in Add server** and
**Add server**; until then the panel says so. Without such a game the link stops at this preselection and the panel says
so: start the game yourself with this server in its connection settings (if a game in your list has this title on this
server, the panel says to press **Use** on it for the line to give the game), then choose the room in the game's online
lobby. Game ports never register a link handler; the app stays the only one.

A join link is read as strictly as an add link, with all three settings required, each once:

- `server` is `HOST` or `HOST:PORT`, with the same host and port rules as an add link; an IPv6 address with a port goes in
  brackets (`[2001:db8::1]:36100`), and no port means 36100.
- `title` is 1 to 12 letters, digits, `-` or `_`, as a game's title communication ID; it is shown in upper case.
- `room` is a room number as the server gives it: decimal digits without a sign or leading zero, from 1 to
  18446744073709551615.

No other settings (not even `port` or `name`), fragments or paths are accepted and the whole link is at most 2048 bytes.
A refused join link is handled like a refused add link: the app opens with the same note, never the link's text, no
server or setting is saved, nothing contacts any server named in the link, and the reason goes to standard error. A valid link reaches a running
app over the same authenticated reopen exchange as an add link (in its own signed `join` field), and only the page opened
by that new launch link gets it. In a Host only workspace, or on first run before you choose a workspace, the app only
shows a message that joining is done from the Play page: choose Play or Both, then open the link again.

```sh
re-psn-app open-url 're-psn://join?server=play.example.org&title=NPWR00860_00&room=42'
```

## The check command

```sh
re-psn-app check [-timeout 5s] HOST:PORT
re-psn-app version
```

`check` uses a throwaway name/title, sends HELLO and SEARCH_ROOMS, prints reachability/round-trip results and closes.
It returns 0 for success, 1 for failure and 2 for malformed command arguments. It does not configure or connect your game.
Canceling a completed/partially sent request does not undo a server-side action; interrupted protocol writes close
the connection because a partial frame cannot safely be reused.

## Saved servers file

`servers.json` sits beside `re-psn.ini` and holds the Play screen's saved-servers list:
`{"version": 1, "servers": [{"name": "...", "server": "host:port", "status_url": "..."}]}`. At most 64 entries, names of 1 to
64 characters without control characters, a `host:port` that the settings file would accept, an optional `http://` or
`https://` status URL without a user name or password, and no two entries with the same server and status URL once
host names are lower-cased and default ports dropped. Checking **Show this server's rooms** on any entry writes version 2
with `"partner": true` on each checked entry. This choice requires an HTTPS status URL, or an HTTP status URL on your local
network. With the choice off for every entry, the app writes version 1; older app builds read only version 1 and refuse a version 2 file whole. Export keeps the choice and import clears it for
each imported entry. The file is at most 64 KiB, mode 0600, and written by atomic replacement. The app accepts versions 1
and 2, and the room watching field is allowed only in version 2. Unknown fields and trailing data are refused. An unreadable
file is reported and never overwritten. Last-check results are not stored in this file; see Check history below. See
[Saved servers](../docs/client-ui.md#saved-servers).

Room watching contacts only saved servers with **Show this server's rooms** checked. While the desktop page is active, it
reads each watched server's status page about every 30 seconds, with up to 5 seconds of jitter. It waits 60 seconds after
two identical answers and up to 5 minutes after repeated failures. Each request is a GET from your address with no player
name or access token. Entries that share a status page share its requests and answers. Polling pauses after 15 seconds without
a state read. Results stay in memory. Play shows them under **Other servers you saved**, with status, room and player counts,
and expandable member names. When a watched room with players matches a title communication ID in Play or your Games list
(letter case does not matter), and that server is not already your Play target, **Play there**
sets the saved server as your Play target for the next time you press **Save & check server**.

## Check history file

`check-history.json` sits beside `servers.json` and keeps the last 10 finished Check results of each saved server on this
computer: `{"version": 1, "servers": [{"key": "...", "samples": [[time, status, ms, rooms]]}]}`, where `time` is Unix
seconds, `status` is 0 (unavailable) or 1 (reachable), `ms` is the round trip (0 unless reachable) and `rooms` is the room
count, at most 200, or -1 when the server was unavailable or the check read no room list. The `key` is the 64-character lowercase hex SHA-256 of the saved server's address and status URL, so the file holds
no names, room titles, error text, addresses or status URLs, and a long address makes no difference. Nothing is sent
anywhere. At most 64 servers, 64 KiB, mode 0600, written by atomic replacement. Removing a server, or changing its
address or status URL, deletes its history; renaming it keeps it. A file that is damaged or from a newer app is left as it is and
history stays off, and the Saved servers panel says so. The keys cannot be read back, but someone who has the file and already
knows an address can check whether it is in the list.

The Saved servers table shows it in a Recent checks column: one character per kept check, oldest first (a low, middle or
full block for a Fast, OK or Slow ping, a cross for not reachable, named in words for screen readers), a line such as
"Reachable 9 of last 10 · best 18 ms, worst 240 ms" and how long ago the newest check ran, or a dash with no history. The
page gets only counts, round trips and the newest time in the saved-servers state, never the file. **Clear** on a row, or
**Clear history** under the table after a confirmation step on the page, deletes those results (`POST
/api/servers/clear-history` with `{"server", "status_url"}` or `{"all": true}`, behind the same private session and Play role as
the other saved-server actions) and rewrites the file; `servers.json` and the latest result in the table are not changed.
When a write fails, the results stay cleared in the app, the panel says the history could not be saved, and the next
Check or list change writes the file again.

## Games file

`games.json` sits beside `re-psn.ini` and holds the Play screen's games list:
`{"version": 1, "games": [{"name": "...", "server": "host:port", "status_url": "...", "player_name": "..."}]}`, version 2 with a
`"title_id": "..."` on some entries, or version 3 with a `"program"` and `"args"` on some entries. At most 64
entries and no two with the same name; a name of 1 to 64 characters without control or text-direction characters; `server` and `status_url` the
address pair of a saved server, valid as in the saved-servers file, with `server` made only of letters, digits, dots, dashes, underscores, colons and square brackets; an optional `player_name` that the settings file would accept
as an online ID (3 to 16 letters, digits, `-` or `_`), and an optional `title_id`, a title communication ID of up to 12 letters,
digits, `-` or `_`, for matching watched rooms; letters are stored in upper case. While any game has a title ID the file is version 2, which needs this app
version or newer: older builds refuse it whole and report it as unreadable. With no title IDs the app still writes version 1,
and a version 1 file with `title_id` is refused. `program` is the full path of the program **Play** starts for that game
(on Windows a drive-letter path to an `.exe`), and `args` its arguments, 1 to 1024 bytes each, at most 32, without
control, text-direction, line-separator or invisible characters (the same rule as `program`). `allow_shared: true` (written only when on, and only with a `program`) is the per-game option to
allow a program others can change (see [Play](#play)); it, too, needs version 3. `program_confirmed` (the program's resolved path, size, modification time and an identity of the
file: device, inode and change time on Linux, volume serial number, file index and change time on Windows) is written
by the app after you confirm a program at Play. While any game has a program the file is version 3, which needs this app
version or newer; without one the app writes version 2 or 1 as before, and an older version with these fields is refused.
The file is at most 64 KiB, mode 0600, written by atomic replacement,
and read strictly (unknown fields, a different version or trailing data are refused). An unreadable file is reported and never
overwritten. It holds no keys or tokens. The app starts a program from it only when you press Play (below). See
[Games](../docs/client-ui.md#games).

`games-last.json`, beside it, remembers which game you last started with **Play** for each title ID:
`{"version": 1, "last_used": {"NPWR00860_00": "game name"}}`. The join-link panel only uses it to choose that game first
in its list; you still press **Play**, and a program is still confirmed as above. A record whose game was removed,
renamed, or no longer has that title ID or a program is ignored and dropped at the next start; a missing or unreadable
file counts as empty and is replaced at the next start. It is written the same way as `games.json` (mode 0600, atomic
replacement) and holds only title IDs and game names.

### Play

**Play** starts a saved game's program, and only when you press it in the app window. The program is set only by you, in
the Games panel (**Add game** or **Edit**); no link, server, status page, watched feed or import can set or change it or
its arguments.

- Saving a program checks it on this computer. Links in the path are resolved, and the resolved path is what is saved,
  shown, checked, confirmed and started. It must be a full path to an existing regular file (not a directory or
  device). On Linux and macOS the file must be executable, not writable by group or others, and owned by you or by root,
  and so must every folder above it up to `/`: each must belong to you or to root and be writable by no one else,
  unless it has the sticky bit (as `/tmp` does). Someone who can change such a folder could put another file in the
  program's place. A refusal names the file or folder.
- That rule refuses some common setups: a game on a shared NTFS or exFAT drive mounted open to everyone on Linux (as
  dual-boot Proton players often have, mode 777 or `umask=000`), a home folder writable by your group, and macOS
  `/Applications`, which the admin group can change. For such a game, tick **Allow this program even though other users
  can change it or its folders** in **Add game** or **Edit**. It lifts only the owner and write checks on the program
  and its folders, for that game; the file must still exist, be a regular executable file at a full path, and the
  Windows rules are unchanged. Windows has no owner or write check, so there the option lifts nothing; it is still
  saved, and turning it on or off still asks for the confirmation again. The risk, plainly: any other user or program
  on this computer that can write to that file or one of those folders can replace the program or what it runs, and
  Play would then run their code as you. Use it only for a drive or folder no one you do not trust can write to, and
  prefer fixing the mount or the folder when you can: for an NTFS or exFAT drive, mount it as yours with
  `uid=<your uid>,gid=<your gid>,umask=022` (or `fmask=022,dmask=022`) in `/etc/fstab`, which keeps the files
  executable but lets only you change them; for a folder you own, `chmod go-w`. In the app only the Games panel sets the option;
  no link, server or import can (a hand edit of `games.json` can, like any other field). While the program or a folder
  above it is still open to others, the option cannot be turned off: saving the game without it is refused, as adding it
  would be. While it is on, the Play confirmation says that other users of this computer may be
  able to change what the program runs, and does not promise to notice a replaced file (another user could swap it
  between the check and the start); turning it on or off asks for the confirmation again.
  On Windows only an `.exe` is accepted (a `.bat` or `.cmd` file would run through `cmd.exe`, a shell), with a drive
  letter, no `:` after the drive, no device name such as `CON` or `COM1` as any part, and no part ending in `.` or a
  space. For a launcher script on Windows, use an `.exe` that runs it. Proton or Wine games use a launcher program you
  pick, such as a script on Linux. The check runs again at every Play; if the saved path has since become a link, Play
  refuses until you save the program again.
- The first Play after a program, its arguments or the option above are set or changed shows the full resolved path and each argument on
  its own line, as entered, and asks you to confirm. The answer is remembered for that game until the resolved path,
  any argument or the option changes, or the file there is replaced or written to: the app compares its size and modification time
  and, on Linux, its device, inode and change time, on Windows its volume serial number, file index and change time. It
  does not check what the program itself runs or reads. The confirmation guards against a program you did not mean to
  run, set by mistake or changed on disk; it is not a protection against someone who holds the session token (see the
  last point), who can confirm as well as you can.
- The app starts the program directly with its own path: no shell, no search of `PATH`. That is only about how Play
  starts it. You can choose a shell or interpreter as the program (`cmd.exe`, `powershell.exe`, `wsl.exe`, `/bin/sh`,
  `python3`), and its arguments then do what they say, such as running a command or a script; choose one only when
  that is what you want. Its arguments are the saved ones, one per box, exactly as typed. Its working folder is the
  program's folder, it gets no input, its output is discarded, and it runs on its own: the app does not wait for it or
  read anything from it. On Linux no open file of the app other than standard input, output and error (descriptors 0
  to 2) reaches it, and on Windows only the standard handles are passed; other Unix systems are not covered by this.
- Its environment is the app's own with every `PSNR_*` variable removed, plus `PSNR_SERVER=host:port` (the game's saved
  server, or a join link's server once you saved it), `PSNR_TITLE` (the title ID, 4 capital letters, 5 digits, `_` and 2
  digits) when the game or link has one, and `PSNR_ROOM` (a room number from 1 to 4294967295) only for Play from a join
  link's panel. Each value is checked first; a value that fails its check is not sent, nothing starts, and Play says why.
- The request names the saved game and carries what the page showed (program, a key for the program and its arguments,
  server, title, room). The app refuses it when that no longer matches: after an edit in another tab, or when a newer
  join link has arrived since the page showed the room (then open the newest link). In a join link's panel, Play takes
  no click for about a second after the link is shown.
- Session token: in a browser tab, anyone holding the app's session token can set a program and confirm it, and so run
  a program as you; the app cannot tell a click from a request made with the token, so the confirmation above does not
  stop them. What stops that is how the token is kept: it is handed only to the page through a one-use launch link,
  every request must come from the app's own loopback origin (Host, Origin and Sec-Fetch checks), and the page's
  Content Security Policy allows no outside script.
- Window key: when `re-psn-window` started the app (the usual start when the window is installed), the token alone is
  not enough. Every action, Play and program changes included, must also carry a window key that the app hands only to
  the window, through the same private file as the launch link; the window gives it to its own page, which sends it
  with each request and never stores it. A browser tab opened onto that app can look but not change anything; to use a
  browser tab, close the window and start the app with `re-psn-app ui --browser`. An app started in a browser keeps the
  token-only rules. See [Client UI](../docs/client-ui.md#window-key) for what the key does and does not cover.

Without a program, a game works as before: **Use** shows the line to give it. A game that does not read `PSNR_ROOM`
still lands on the right server; choose the room in its lobby.

## Settings file

Settings live in `$XDG_CONFIG_HOME/re-psn/re-psn.ini` when that variable is absolute, else
`~/.config/re-psn/re-psn.ini`; Windows uses `%APPDATA%\re-psn\re-psn.ini`. The profile defaults to its `profile/`
subdirectory. `ui --config FILE --profile-dir DIR` selects separate locations; directories containing private state
must be private. INI writes preserve unknown keys/comments and use temporary replacement.

| Section | Key | Meaning |
|---|---|---|
| `[app]` | `mode` | `play`, `host` or `both`; selecting it starts nothing |
| `[app]` | `theme` | `dark`, `light` or `system`; browser defaults to dark |
| `[app]` | `setup_done` | `true` or `false`; whether the first-run checklist is finished or skipped. When unset (a settings file from before the checklist) it counts as done; the first workspace choice in the interface stores `false` |
| `[player]` | `name` | Optional player display name; Host needs none |
| `[server]` | `server` | Remote game target, `HOST:PORT` |
| `[server]` | `status_url` | Explicit HTTP(S) read-only status base |
| `[server]` | `status_token_file` | Optional local reader-token path; never shown in the frontend |
| `[host]` | `address` | Independent literal game IP:port; defaults to 127.0.0.1:36100 |
| `[host]` | `relay` | `true` or `false`; applied on explicit host start |
| `[social]` | `origin` | Explicit HTTPS friend companion origin |
| `[social]` | `ca_file` | Optional locally trusted CA path; otherwise system trust |
| `[colours]` | `dark_background` ... `light_bad` | The browser's custom colours: `MODE_SLOT`, with mode `dark` or `light` and slot `background`, `surface`, `text`, `muted`, `accent`, `good`, `warn` or `bad`, each `#rrggbb`. A missing or bad value uses the default for that slot and never stops the file loading; Settings writes only colours that differ from the default. See [Colours](../docs/client-ui.md#colours) |

There are no includes, execution, interpolation or `~` expansion. Unknown lines are retained; duplicate known keys
and invalid known values are refused. Credentials are not stored in the shared game networking INI.

## Dependencies

The server module has none. The app module has these, pinned in `go.mod` and `go.sum` (`go mod verify` checks them, CI builds
with `-mod=readonly`, and `govulncheck` runs on the module):

| Module | Version | Why | Licence |
|---|---|---|---|
| [charm.land/bubbletea/v2](https://github.com/charmbracelet/bubbletea) | v2.1.1 | the terminal UI's event loop and renderer | MIT |
| [charm.land/lipgloss/v2](https://github.com/charmbracelet/lipgloss) | v2.0.6 | colours, frames and layout | MIT |
| [github.com/charmbracelet/x/term](https://github.com/charmbracelet/x) | v0.2.2 | the "is this a terminal" check (already needed by the two above) | MIT |

The `re-psn-app` archives carry the licence texts of these modules in `THIRD-PARTY-GO.txt`. The program also links the modules those three need: `github.com/charmbracelet/colorprofile`, `ultraviolet`, `x/ansi`, `x/termios`
and `x/windows` (MIT), `github.com/clipperhouse/displaywidth` and `uax29/v2` (MIT), `github.com/lucasb-eyer/go-colorful` (MIT),
`github.com/mattn/go-runewidth` (MIT), `github.com/muesli/cancelreader` (MIT), `github.com/rivo/uniseg` (MIT),
`github.com/xo/terminfo` (MIT), and `golang.org/x/sync` and `golang.org/x/sys` (BSD-3-Clause). The framework also uses the
already pinned `golang.org/x/sys` directly for OS writer locks and Windows atomic replacement. No dependency version
is added or changed by the framework. The module graph (`go list -m all`)
also has modules that only their tests or their own dependencies' tests use (`aymanbagabas/go-udiff`, `bits-and-blooms/bitset`,
`charmbracelet/x/exp/golden`, `clipperhouse/stringish`, `golang.org/x/exp`); they are not built into the program. None needs cgo. Bubbles is not used.

## What the client does not do yet

The app starts a game only through [Play](#play) and does not join rooms itself; it does not implement a recomp's trophy/HLE semantics, verify earned trophies, award platinum,
upload trophies or provide live friend presence/invitations. It does not authenticate legacy gameplay names or create
GitHub/Discord verification badges. Extra theme presets remain a separate feature, and the terminal UI does not use
the browser's custom colours.

Windows/Linux binaries are built. Linux synthetic browser/host/SDK checks and Windows PE controller/profile/SDK
checks under Wine provide separate evidence; Wine is not native Windows. The Windows server's UDP setup is unsupported
by the tested Wine environment (`WSAIoctl`, error 10045), so native Windows hosting is not established by those runs.
No physical Windows desktop, native Windows game runtime, real title or hosted deployment is certified.
