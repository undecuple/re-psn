# Optional desktop client

Run `re-psn-app` or `re-psn-app ui` to open the Windows/Linux client. When `re-psn-window` is installed beside it, as in the
release archives, the client opens in that window (see [The native window](#the-native-window)); otherwise, or with
`--browser`, it opens in your browser. The app serves its own
interface on a private loopback address; no website account, frontend package manager or external asset is needed.
Its dark colors, local monospace fonts, compact metadata and double frames follow
[undecuple/me](https://undecuple.github.io/me/). Settings also offers Light and System appearance and
[custom colours](#colours).

This guide describes the current source. Published app archives can predate this interface and its paired host
component. Games still connect directly to the standalone server without this app, a profile or a friend account.

## Choose a workspace

![First run: three cards to choose Play, Host or Both; choosing one starts no server and creates no identity](img/app-welcome.png)

| Workspace | What it does |
|---|---|
| **Play / connect** | Select/check a remote game server, inspect public snapshots and use optional local trophies/friends. |
| **Host** | Configure a local game bind/relay and explicitly start or stop the server owned by this app. No player identity is required. |
| **Both** | Keep those two configurations independent. An explicit action can set the Play target to your local host. |

Selecting a workspace or saving settings starts no host, trophy broker or registration. Local-only trophy setup does
not need a remote server. Role-appropriate controls stay separate; a successful check is labeled reachability, not a
live game session. The app does not change a recomp's networking files. It starts a game only when you press **Play** on a
saved game that has a program (see [Games](#games)), and it does not join rooms itself.

After you choose a workspace for the first time, a short **Getting started** checklist lists what is set (server, name,
whether the server was checked; for a host, its listen address and whether it is running). It only reads your saved
settings: its buttons open the matching page and nothing is contacted. **Skip setup** (or **Finish setup** once every
row is done) hides it for good; if you only open a row's page, the checklist comes back when you reload. A settings file from
before the checklist never shows it. The Play page also shows how long ago the last check finished and a plain next step; a
check is still not a game session.

## Play and read-only snapshots

![Play: a checked game server at 127.0.0.1:36100 with its status URL, the address to copy into the game, and Find on your network below](img/app-play.png)

Enter a game `HOST:PORT` and optionally the server's HTTP status URL. Choose **Save & check server** explicitly.
Protocol filters let you select a title/leaderboard; an HTTP source supplies its public room and board summaries.
The result records when the check completed. It closes the protocol connection afterward.

The ordinary game protocol does not report every field shown by `/api/stats`. A status source can fail independently
of game reachability; a failed check retains its explanation. Invite-only room details stay private. A status-reader
credential never grants host control. See [native status configuration](../app/README.md#optional-native-http-status).

A check only shows what the server told it. Without a title ID or a status URL the game connection says hello and
stops, so the server counts as reached but no rooms are listed; the page says so instead of showing an empty table
as if the server were empty. A status page also reports how many unlisted rooms exist; the page shows that count
(never their names) and nothing for it after a check that used only the game connection. After a check, **Copy address**
copies the game server address you saved; if the browser blocks copying, the address is selected and you copy it with
Ctrl+C. When a check fails, the page lists a few things that may be the cause (the port, a firewall or router that
does not forward it, a server that is not running, a status page that needs a token). They are places to look, not a
diagnosis. Checking a server does not join rooms or start games.

The Play page also has a **Find on your network** panel. **Find on my network (broadcasts to this subnet)** first asks
one question in the page; if you press **Send the broadcast**, the app sends one small discovery message to the
networks this computer is connected to and listens for about two seconds. Only servers on the same local network that
were started with discovery turned on answer, and the message does not cross a router. Each answer is shown with the
server's address, the name it gives itself, its player count and version (up to 16 are listed, and the text is what the
server says about itself, not verified). **Use** puts an address in the Game server box and clears the status URL box;
nothing is saved and that server is not contacted until you press **Save & check server**. The port searched is the one in the box when it has a
port, else the saved server's, else 36100. The list is kept only in the app's memory, is dropped when you save settings or use a saved
server, and is never refreshed on its own. A second press while a search runs is refused.

### Connection doctor

The Play page has a **Connection doctor** panel for a game that cannot connect. **Run connection doctor** checks the
saved game server (not the unsaved box, and never the status URL) and shows a checklist. Each line has a word and a
sign, not only a colour: OK, Check, Problem, Could not tell or Not tried. A line that fails or looks risky says what to
try. A run takes up to about 15 seconds; it is never repeated on its own, and the answer is kept only in the page and
dropped when the saved server changes. While the Play boxes hold unsaved edits the button waits and says to press Save &
check server first.

A server can have its own rules for each game, such as whether it relays. So the doctor says hello under a title
communication ID: the one under **Protocol filters** on the Play page (as **Check** does), else the one your saved games
give for this server when they name a single one. Without a title ID it uses a made-up one, so the server applies its
default rules; the UDP probe and Server relay lines then say so, because your game may get other rules. A title ID
that is not 1 to 12 letters, digits, `-` or `_` is refused.

| Step | What the app does | What it can say |
|---|---|---|
| Server address | looks up the name (IPv4 is needed) | not found, no answer in time, only IPv6, or the addresses found |
| Game port (TCP) | connects and says hello under a throwaway name and the title ID above, as Check does | refused (wrong port or server not running), no answer in time (a firewall may be blocking), or not a re-psn server |
| UDP probe | sends a few UDP probes ([protocol](protocol.md#92-probe)) from a socket of its own to the same port, and takes a reply only from the server's address and that port | answered, or no answer; with no answer it lists the likely causes (this computer's firewall, a network that blocks UDP, the server's UDP port, direct connections turned off for the game on the server, or UDP leaving from another address than the game connection, as on some VPNs) because it cannot tell which |
| Address the server sees | compares the address the server reports with this computer's own addresses | no router in between, a server on the local network, behind a router (NAT), or an address in 100.64.0.0/10 (carrier-grade NAT or a VPN overlay) |
| UDP port kept | compares the port the server saw with the one the probe left from | kept or changed. One server cannot show whether a router gives each other player a new port (symmetric NAT), so the doctor says so instead of guessing |
| Server relay | reads the relay flag the server sends after hello | on, or off (players must reach each other directly), for the title ID used or for the server's default rules |

The advice is generic: allow the app and the game through the firewall, forward the game's UDP port (3658 unless the
game is set to another) on the router, look up the router's internet (WAN) address to spot carrier-grade NAT at home,
where port forwarding does not work, check the address with the server operator, or ask the operator whether the relay
can be on. The doctor cannot test a connection to another player, and it does not sign in, so on a server that wants a
sign-in pass the UDP line says it could not tell.

**Copy report** copies a plain-text report of the same checklist for asking for help. It holds the app version, the time,
the game server address, the title ID checked (or that none was) and the results. It holds no passwords, tokens or keys
and no other player's name, and this computer's public address is cut to its first two numbers (such as `198.51.x.x`). When the game server is this
computer's own public address (a server you run at home), its address is cut the same way and its name is withheld. The
report keeps in full the game server's address and name and the addresses the name points to, and this computer's local
network, link-local and 100.64.0.0/10 (VPN or carrier-grade NAT) addresses; it says so at the end. Check it before you
post it publicly.
If the browser blocks copying, the report is selected for Ctrl+C.

**Refresh local view** reads the local controller/profile state. It does not automatically check the remote game
server or refresh a friend relay. Those network actions have their own explicit controls.

## What the words mean

"What do these words mean?" sits at the bottom of the app and explains its own terms in plain words: Play target, game
server, status URL, Reachable (the last check completed; not a live game session), saved servers, owned host, Both, the relay
on a host (game traffic between players who cannot reach each other) and the friend relay (a separate friends service). It
needs no extra step to open.

## Saved servers

See [Servers you can try](servers.md) for addresses you can copy and add by hand.

A website can also offer a `re-psn://add?server=...` link. Clicking it opens the app on Play with the **Add server** form
filled in and a note saying so (in a Host only workspace, or on first run before you choose one, it only says where Saved
servers are; choose Play or Both and open the link again). No server or setting is saved, and nothing contacts the link's server,
until you press **Add server**; starting the app still does its usual refresh of the servers you chose to watch. **Cancel**
clears the form.
Links can only fill in this form. How they are checked, registered and turned off:
[Add-server links](../app/README.md#add-server-links).

A room list can offer a `re-psn://join?server=...&title=...&room=...` link. It opens Play with the Game server box and the
title communication ID preselected, the Public rooms table set to show only that room ID once a check of the link's server
has listed rooms ("Room N will be shown after Save & check server" until then, with no rows; "Showing room N from a link",
with **Show all rooms**, after; the typed filter is left alone), and a **Join a room from a link** panel that says what the
link asks for and from which server (and whether that server is in your saved servers; **Fill in Add server** offers the Add
server step if not). The panel shows the room ID with **Copy room ID** and follows what you save or check. **Dismiss**
closes it, clears the room and puts the Play boxes back to your saved settings. No server or setting is saved, and nothing
contacts the link's server, until you press **Save & check server** or another button; starting the app still does its usual
refresh of the servers you chose to watch. In a Host only workspace, or on first run before you choose one, the app only
shows a message: choose Play or Both, then open the link again. A link never starts anything. When a saved game has the
link's title ID and a program, the panel shows **Play** with that game (choose one when several have it; the one you last
started for that title is chosen first) and says what Play
starts: the program path, its arguments, and `PSNR_SERVER`, `PSNR_TITLE` and `PSNR_ROOM`. Play uses the link's server only
once you saved it with **Add server**. Otherwise start the game yourself and choose that room in its online lobby. A join
link the app refuses opens it with the same note as a refused
add link, never the link's text. Details: [Join links](../app/README.md#join-links).

![Saved servers: two loopback test servers, each checked three times (ping 18 ms, Fast; Reachable 3 of last 3), with Edit on each row; above, the watched Bob test server shows its one room, 1 of 2 players](img/app-servers.png)

Below the Play target, **Saved servers** is a list you keep yourself. Add a name, a game `HOST:PORT` and optionally a status
URL; the list holds at most 64 entries. **Check** asks one server, **Check all** asks every entry (a few at a time, up to
five seconds each, after a confirmation that says how many), and **Use** copies an entry into the Play target above, which
you then save and check as usual. **Copy address** puts the entry's game server address on your clipboard and says so; if
the browser refuses, it selects the address and tells you to press Ctrl+C (Cmd+C on a Mac). It contacts nothing and changes no
setting. **Export list** downloads the list as a small JSON file, and **Import a list** reads one
back (yours on another computer, or one a friend sent): a confirmation first says how many entries it will add and how many it
skips because they are already in your list or the list is full. Imported entries are added as "Not checked"; import contacts
no server. A file that is not a valid list (an unknown field, an unsupported version, a bad address, a status URL with a password, a
duplicate, more than 64 entries or 64 KiB) is refused whole and changes nothing.

Use **Edit** on a row to change a saved server in place; **Cancel** leaves it as it was. A name change keeps the server's
last check and check history. Changing its game server address or status URL makes it a different entry: its last check and
its check history are deleted, and it shows "Not checked" until the next Check. Games that use the server move to the new
address and status URL, so their **Use** keeps working. A game needs a plain address (letters, digits, dots, dashes, colons
and square brackets), so an edit to any other address is refused while a game uses that server.

When adding or editing a server, **Show this server's rooms** saves your choice and marks the row "Watching rooms". The box
starts unchecked for new entries. It requires an HTTPS status URL and also accepts HTTP if the status URL is on your local
network. **Import a list** leaves the box
unchecked for each imported server. While any entry has the box checked, `servers.json` and an exported list are written as
version 2, which older app builds refuse whole (they report the saved servers as unreadable and leave the file unchanged).
Uncheck every box before going back to an older build or sending your list to someone who uses one.

Room watching contacts only the saved servers whose boxes you checked. The app reads their room feeds every 30 to 35
seconds while the page is active, every minute after two identical answers and up to five minutes apart after repeated
failures. Polling pauses after 15 seconds without a state read. Each request is a GET from your address with no player name
or access token. Entries that share a status page share its requests and answers. The results stay in memory.

The app asks for `/api/rooms` first. If the server answers 404, the app reads `/api/stats` and keeps using it for that
status page for 10 minutes before trying `/api/rooms` again. Any other failure, such as 401, is reported without asking
`/api/stats`. To make a server watchable, its operator can enable
`-public-rooms` while keeping `-http-token` on for the rest of the status listener.

On Play, **Other servers you saved** shows each watched server's status, public rooms and player counts. Expand a room's
**Members** to see the names. A name is followed by the server's [display tag](api.md#display-tags), such as
`Ratchet ·a3f9`, for a player who has not signed in, or by `✓` for a player signed in with a pass; the Play rooms table
and the advanced terminal's status view show names the same way. A tag only tells connections apart on that server and
changes when the player reconnects; it is not an account. The mark does not prove who the player is either: a pass is
not tied to the name. Player names (room members and owners, leaderboard leaders, here and in the terminal
views) are shown by the server's [display rule](api.md#display-tags): only ASCII letters, digits, `-` and `_`, the
characters of a PSN online ID, are shown, and every other character shows as `?`, so a name cannot pass for a mark or a
second player. Each member is its own item, with the mark or tag as a separate item after the name. A game whose players
use accented or non-Latin letters shows `?` for them here; ASCII letters that look alike, such as `I` and `l`, still look
alike. The app keeps the names as the server sent them. A server before display tags shows bare names. Older results
show their age and the rooms are dimmed. If a room with players has a title
communication ID that matches the one in Play's protocol filters or in your Games list (letter case does not matter), and that
server is not already your Play target, **Play there** selects that saved server as your Play target.
You still press **Save & check server** when you are ready.

Once you have saved a server, the Play form also has a **Fill from a saved server** drop-down above the Game server box. Choosing an
entry fills the Game server and Optional status URL boxes (an entry with no status URL clears that box) and says so; it
contacts nothing, and you still press **Save & check server** when you are ready. If you have typed text that is neither a
saved server nor your saved setting, you are asked before it is replaced. The drop-down goes back to "Choose a saved
server" when the two boxes no longer match a saved server. With no saved servers the drop-down is hidden and the form says that you can
save one further down the page. **Manage saved servers** jumps to the list below.

The check buttons run on demand. The app never fetches a list from anywhere. [Servers you can try](servers.md) is a page for people to read, and the app does not read it. Entries on a loopback, private or link-local
address (for example `192.168.0.5:36100` or `localhost`) carry a
"local network address" tag, so you can see when a check would reach inside your own network. A check shows reachable or
not, when it ran, its Ping (the round trip in milliseconds: under 100 ms is Fast, under 250 ms is OK, anything more is Slow) and
how many public rooms it saw. Rooms shows a dash when the server was not reachable or the check read no room list. The latest result is shown in the app; the last 10 results of each
server are also kept on this computer, in a small file in the app's settings folder. That file is never sent anywhere. The
keys cannot be read back, but someone who has the file and already knows an address can check whether it is in the list.

The **Recent checks** column shows those kept results: a row of small marks, oldest first, one per check (a low block for
Fast, a middle block for OK, a full block for Slow, the same bands as the Ping column, and ✕ when the server was not
reachable), then a plain line such as "Reachable 9 of last 10 · best 18 ms, worst 240 ms" and when the newest one ran
("Checked 3 min ago"). Screen readers hear the marks as words ("Last 10 checks, oldest first: fast, fast, not reachable, ...").
A server with no kept results shows a dash. **Clear** on a row deletes that server's kept results; **Clear history** under the
table first shows a short step on the page that says how many servers it affects, then deletes them all after **Clear all
history** (**Cancel** or Escape leaves them). Clearing keeps your saved servers and the latest result. Home shows nothing new.
If the history cannot be saved on this computer, the panel says so and the app tries again after the next Check or change to
the list.
If the file was made by a newer app or cannot be read, the panel says so, nothing is shown or cleared and the file is left as
it is. A check never sends the Play
status-reader token, and **Use** forgets that token file when the status URL changes, as saving settings does. A status URL
that answers with a redirect counts as unavailable: it is not followed.
A check that is cut short (you close the page) records nothing, so it never replaces an earlier result. Stopping the app waits
for a running Check all to finish, which takes at most five seconds per server in the batch.

The list is stored in `servers.json` beside `re-psn.ini` (private, mode 0600, replaced atomically). If that file cannot be
read, the panel says so and leaves the file as it is. Names are shown as plain text.

## Games

Below the saved servers, **Games** remembers which saved server each of your games uses and, if you want, the online ID to
play under there. **Add game** takes a name you choose (1 to 64 characters), one of your saved servers, and an optional online ID
(3 to 16 letters, digits, `-` or `_`). **Optional title communication ID** (up to 12 letters, digits, `-` or `_`, such as
`NPWR00001_00`, stored in upper case) lets Play match this game to watched rooms. While any game has one, `games.json` is version 2, which needs
this app version or newer: older builds refuse the whole list and report it as unreadable. Remove the title IDs before going
back to an older build; with none the app writes version 1 again.
The list holds at most 64 games and no two share a name. **Use** copies the game's saved
server and status URL into the Play target and, when the game has an online ID, into your settings; a game with none leaves your
saved online ID alone. Like **Use** for a server it forgets the status-reader token file when the status URL changes, asks first
if you have unsaved edits, and contacts nothing: you still press **Save & check server** when you are ready. Then the page shows
the line to give your game, such as `PS3_NET_ONLINE=1 PSNR_SERVER=play.example.org:36100 PS3_NP_ONLINE_ID=Gamer_9`, with a
**Copy line** button. The line is text for you to use. It is built only
for a plain address (letters, digits, dots, dashes, underscores, colons and square brackets); a saved server with other
characters in its address cannot be given a game, and if one arrives some other way the page shows no line.

**Optional program Play starts** is the full path of the game, or of a launcher you trust, and **Add an argument** adds a box
for each argument, passed exactly as typed. Only you set these, here; **Edit** on a game fills the form to change them. Saving
checks the path on this computer and saves it with any links resolved: it must exist and be a regular file; on Linux and
macOS executable, not writable by group or others and owned by you or root, in folders up to `/` that belong to you or
root and that no one else can write to (a folder with the sticky bit, such as `/tmp`, may be); on Windows an `.exe` (a
`.bat` or `.cmd` file would run through a shell). A refusal names the file or folder. That folder rule refuses a game
on a shared NTFS or exFAT drive mounted open to everyone on Linux (common for dual-boot Proton players), in a home folder
writable by your group, or in macOS `/Applications` (which the admin group can change). For such a game, tick **Allow this
program even though other users can change it or its folders**: it lifts only the owner and write checks on the program
and its folders, for that game, and nothing else (the file must still be a regular executable at a full path). Windows has
no such check, so there it lifts nothing, though it is still saved and turning it on or off asks again. The risk: anyone
else on this computer who can write to that file or folder can replace what Play runs, and it then runs as you. Prefer
fixing the mount (for NTFS or exFAT, `uid=<your uid>,gid=<your gid>,umask=022` in `/etc/fstab`) or the folder's
permissions when you can. In the app only this form sets the option; no link, server or import can (a hand edit
of `games.json` can, like any other field). While the program or a folder above it is still open to others, the option
cannot be turned off: saving the game without it is refused, as adding it would be. A game with a program gets a **Play** button. The first Play after the
program, its arguments or that option are set or changed shows the full resolved path and each argument on its own line, and asks you
to confirm (with the option on, it also says other users of this computer may be able to change what the program runs,
and it does not promise to notice a replaced file, since another user could swap it between the check and the start); the
answer is kept until the path, an argument or the option changes, or the file there is replaced or written to (the
app compares its size and modification time and, on Linux, its device, inode and change time, on Windows its volume
serial number, file index and change time). Play starts the program directly, without a shell, with no input and its
output discarded (on Linux with no open file of the app beyond descriptors 0 to 2, on Windows with only the standard
handles; other Unix systems are not covered), and gives it
`PSNR_SERVER` (the game's saved server) and `PSNR_TITLE` (its title ID, when it has one in the `NPWR00860_00` form), with
any other `PSNR_*` variable removed. "Without a shell" is only about how Play starts the program: you can choose a shell or
interpreter as the program (`cmd.exe`, `powershell.exe`, `wsl.exe`, `/bin/sh`), and its arguments then do what they say.
While any game has a program, `games.json` is version 3, which needs this app version or newer. Details:
[Play](../app/README.md#play).

Session token: since Play can start programs, anyone holding the app's session token can run a program as you; the app
cannot tell a click from a request made with the token, and such a holder can confirm a program as well as you can, so
the confirmation is no protection against them. What stops that is the token's protection: it reaches only the
page, through a one-use launch link (the bootstrap), every request must come from the app's own loopback origin (Host,
Origin and Sec-Fetch checks), and the page's Content Security Policy allows no outside script. When the native window
started the app, a copied token is not enough either: see [Window key](#window-key).

A game points at a saved server by its address and status URL, not by a copy. If you remove that server, the game stays in the
list marked "Server removed from your saved servers" and **Use** is refused until you add the server again or remove the game.

The list is stored in `games.json` beside `re-psn.ini` (private, mode 0600, replaced atomically). It holds no keys or tokens.
Which game you last started for each title ID is kept beside it in `games-last.json`, so a join link chooses that game
first; it never starts anything by itself.
If that file cannot be read, the panel says so and leaves the file as it is. Names are shown as plain text.

## Own a local host

![Host: the app's own server running on 127.0.0.1:37100, with its listen address, what to give friends and a warning that a loopback address lets only this computer in](img/app-host.png)

Keep the app's matching `re-psn-host` component beside it (`re-psn-host.exe` on Windows). In Host, choose a literal
IP and port, such as `127.0.0.1:36100`, optionally enable relay traffic and choose **Save & start host**. A LAN/public
bind asks for confirmation; the app makes no firewall or router changes.

While the app's own host is running, the Host page has a **What to give friends** panel. It shows the listen address as
configured and, when the host listens on every interface (`0.0.0.0` or `[::]`), a short list of this computer's
addresses with the port, each labelled loopback, link-local, private network or "may be reachable from outside", with a
**Copy** button (if the browser blocks copying, the address is selected for Ctrl+C). Loopback and link-local addresses
cannot be reached by other computers; a private-network address works only on the same network (or a VPN); people
outside your network need your router to forward the port, as [Connecting](connecting.md) describes. The list is a
guess read from this computer's network interfaces: the app contacts nothing to find a public address and never says
which address friends should use. It is read once for each host start, the first time you open the Host page, and again only
when you press **Refresh addresses**. If the host listens on a loopback address, the panel says that only this computer can
connect and friends cannot reach it.

Below it, the **Host status** panel shows how the app's own host is doing: players connected, public and unlisted rooms,
how long it has run, the limits in force and what it has refused. It reads the host's own private status page on this
computer once, only when you press **Refresh status** (never on its own, never polled), and shows "Read at" with the
local time. The app reads the access token itself and never shows it to the page. A number an older host does not send
is shown as "not reported", a limit of 0 as "no limit", and a host that does not answer gets a plain message. The numbers
are dropped when the host stops or restarts.

The controller starts its trusted component with bounded, fixed settings and checks its private authenticated status
source. Port conflicts and startup failures are errors, not permission to replace another server. The page cannot choose
the owned server's program or its arguments, or control a remote server. The only program the page can have the app
start is a saved game's, which you set in the Games panel; no link, server, status page or watched feed can set it or
its arguments (see [Games](#games)). Advanced source setups can explicitly select a
trusted compatible component through `ui --server-binary PATH`.

**Stop owned host** disconnects its players and ends that child only. Its current rooms/scores use memory storage and
are lost when it stops; local profile/trophy data is separate. Independently started `re-psn` servers remain untouched.
Both keeps the remote Play address separate from the host bind; switching to Play while hosting requires stop confirmation.

For explicit terminal-managed hosting without the browser:

```sh
re-psn-app host serve --listen 127.0.0.1:36100
```

It runs until that controller stops. It needs the trusted server component, not a player profile or account.

## Local trophies

In **Profile & backup**, explicitly create a local profile. In **Trophies**, choose a developer catalog JSON file,
review it and approve it. The backend validates the original document, including duplicate/unknown fields and quotas.
The repository supplies invented examples, not extracted trophy assets.

Select a title and enable game reporting. Give the private descriptor **path** to the recomp's
[trophy SDK adapter](app-framework.md#recomp-developer-contract), never its token contents. The running app renews its
active grant; revoke it or stop the app when finished. Only that profile/title can be queried/unlocked through it.
The runtime must retain its offline fallback and reconcile pending reports after a disconnect, long sleep or new grant.

Reports are monotonic/idempotent local records with a first receipt time. They are game/player supplied, not verified
PSN achievements. There is no automatic platinum, Sony trophy-save importer or remote trophy synchronization.

## Authenticated friends

In Settings, choose the explicit HTTPS origin of a friend companion and, if needed, a trusted local CA file. Saving
settings contacts nobody. Register explicitly in Friends; the host must allow your public identity. There is no
insecure TLS bypass, automatic enrollment or public account directory.

Send a request using the other player's public account ID. Incoming, sent, accepted and blocked lists expose their
appropriate actions. Only the recipient accepts a pending request. Removing/blocking clears the relationship;
unblocking never restores consent. **Refresh from relay** checks remote state; cached snapshots show their fetch time.
Online presence, invitations and join-a-friend are not provided.

The same portable identity can register at several hosts. This makes those registrations linkable; each host still
owns its own registration, moderation and friendship consent. Importing local data cannot recreate another host's
approval or accepted friendships. Key control is not a PSN login or a GitHub/Discord verification badge.
Operators can run the separate [TLS friend companion](app-framework.md#host-an-authenticated-friend-service);
the Host game-server button does not automatically start it.

## Backup and restore

![Profile and backup: a local profile with its public account ID, encrypted backup and restore](img/app-profile.png)

Profile & backup downloads an encrypted recovery bundle using a long, unique passphrase. Keep the passphrase
separately; no server can reset it. The fields clear after the action. The bundle carries your identity/local trophies,
not remote authority, CA trust or live game grants.

Restore is available only for an empty selected profile. It does not replace/merge an existing profile. Use
`ui --profile-dir DIR` or the [CLI recovery commands](app-framework.md#portable-identity-and-encrypted-recovery)
for a separate private location. Stop the controller for that settings file before changing its profile, or select
a separate `--config FILE` for another session. After restore, explicitly authenticate with each relay to fetch its
current state.

## Colours

Settings has a Colours section with eight named colours for each mode, Dark and Light: background, surface, text,
muted, accent, good, warn and bad. Each is a box for a `#rrggbb` value with a swatch beside it, and each mode has a
small preview of every text colour on its background and its surface. Edits show at once on the page for the mode in
use (System follows the computer's light or dark setting); Save colours keeps them, Discard edits goes back to the saved
ones, and Reset to defaults fills in the preset colours, which take effect when you save.

Under the boxes, a contrast check lists in words every text colour (text, muted, accent, good, warn, bad) below 4.5:1
on the background or the surface, for example "Dark: muted on surface is 3.9:1, below 4.5:1; it may be hard to read."
The ratio is rounded down, so a pair just under the limit never shows as 4.5:1. It is a warning: you can still save.
The sums are the same as the [status page's](running.md#status-page-appearance).

The colours are saved in the `[colours]` section of your settings file (see the
[app README](../app/README.md#settings-file)), so they follow your user account on this computer, not the browser. A box
that is empty or not `#rrggbb`, there or in the file, uses the default for that slot; a colour equal to the default is
not written. Save colours is the local `/api/colours` action, behind the same private session as every other
action and open in every workspace.

Only what a changed slot drives is changed; everything a slot you left at its default drives keeps the preset's exact
colour. Each slot drives these page colours:

| Slot | Page colours it sets | Borders and outlines among them |
|---|---|---|
| background | the page | none |
| surface | panels, and the hover and panel-heading shade (surface moved a little toward text) | none |
| text | body text and the brighter heading text | the border of the primary button and the chosen workspace; a button's border on hover; the focus outline |
| muted | quiet text, and small labels and summaries | the top rule of the brand mark, role cards, invite rows and doctor steps; the left edge of a callout |
| accent | links, highlights and selected text | the left edge of a notice, the edge mark of the current page and the chosen workspace, the navigation's focus outline |
| good | good-status words | none |
| warn | warning words | the left edge of a server notice |
| bad | errors and alert words | the left edge of an error notice |

The two frame colours (`--frame` and `--line` in the stylesheet), used for most panel, table, field and button borders
and the double rules, are not slots: they always keep the preset.

Export or import colours, under the buttons, moves them as a short text with no file needed. Export & copy puts both
modes in the box and copies it (when copying is blocked, the text is selected for Ctrl+C). To import, paste such a text
into the box and press Import: the boxes are filled in, any missing or bad colour takes its default and is named, and
nothing is saved until you press Save colours. The text looks like this:

```json
{
 "re_psn_colours": 1,
 "dark": {"background": "#101113", "surface": "#161719", "text": "#9f9e99", "muted": "#7a837c",
  "accent": "#a7d8b0", "good": "#a7d8b0", "warn": "#d9c27e", "bad": "#ac7f7b"},
 "light": {"background": "#fbf1c7", "surface": "#f4e8be", "text": "#654735", "muted": "#654735",
  "accent": "#4f3829", "good": "#2f6b2a", "warn": "#7a4f00", "bad": "#4f3829"}
}
```

Nothing is fetched for colours. The advanced terminal UI does not use them, and the read-only server status page keeps
its own colours in that browser.

## Close, reopen and stop

**Closing a browser tab does not stop the app or its owned host.** Run the same app again to reopen the controller
without duplicating the host. An authenticated local exchange creates a fresh one-use launch link. Explicit profile
or server-component selections that do not match the running controller are refused rather than silently ignored.

Use **Stop app** to stop its owned server, revoke local game reporting and close the controller. Process Ctrl+C also
shuts down what that process owns. The advanced `re-psn-app tui` interface has terminal controls for the same roles;
quitting that terminal controller stops its own host. Neither controller gains authority over an independently started server.

## The native window

`re-psn-window` (`re-psn-window.exe` on Windows, in the app archives next to `re-psn-app`) shows the same interface in a
window of its own, with no tabs or address bar. It is a small [Tauri](https://tauri.app/) program in `app/shell/`: it
starts `re-psn-app ui --no-open --exit-with-parent --window` from its own folder (and nothing else; any `re-psn-app ui` flags it
is given, such as `--config` or `--profile-dir`, are passed on), reads the private one-use launch link from a new private file, shows it in the system web view and deletes the file. The interface, its token
exchange and its limits are those of the browser version, plus the [window key](#window-key).

- **Closing the window stops the app**, like **Stop app**: the window closes the app's standard input, the app stops what
  it owns, and the window waits 8 seconds before it ends the app by force. If the window program itself dies, the
  closed input stops the app too. If the app stops on its own (**Stop app**), the window closes.
- **Starting it:** with `re-psn-window` beside it, `re-psn-app` (or `re-psn-app ui`) opens the window and passes its flags on, so
  one command opens the same app everywhere. `--browser` opens a browser tab instead; `--no-open` and `--url-file` keep their
  headless meaning. If the window program ends with an error within 5 seconds (no web view installed, no display), `re-psn-app`
  says so and opens your browser instead. The install scripts put `re-psn-window` beside the app.
- Running a second `re-psn-window` while one is open opens another window onto the same app; closing it leaves the app
  running.
- It needs the system's web view: WebKitGTK 4.1 on Linux (for example `libwebkit2gtk-4.1-0`), the WebView2 runtime on
  Windows (part of Windows 10 and 11). Without it, `re-psn-app` still opens in your browser.
- It keeps no settings, profile or credentials of its own. The system web view is Chromium (WebView2) on Windows and
  WebKit on Linux, so small differences in how a page looks or behaves are possible and have been checked on Linux only.
- It is not signed. Building it: [BUILDING.md](../BUILDING.md).

### Window key

When the window starts the app, it passes `--window`, and the app writes a window key (32 random bytes, in hex) on a
second line of the same private launch-link file; the window reads both lines and deletes the file. Before the page's own
script runs, the window gives the key to its page as a read-only property, only on the app's own loopback origin, and
the page sends it in an `X-Re-Psn-Window` header with every request. It never goes into a URL, process arguments,
browser storage, the app's answers or its messages.

An app started this way takes **every action** (each `POST` after the launch exchange: Play, saving or confirming a
program, settings, servers, profile export and restore, Stop app and the rest) only from a request that carries the
session token **and** a window key it handed out. The token alone still reads the state. A second window opened onto the
running app gets its own key through the authenticated reopen exchange; the app keeps the last 8 keys in memory.

- **A browser tab onto a window-started app can look but not change anything.** It says so, and the app answers an
  action with a 403 that says why. To use a browser tab, close the window and start the app with
  `re-psn-app ui --browser`.
- **An app started in a browser** (no window installed, `--browser`, or a window that failed to start) keeps the
  token-only rules described in [Games](#games), and a window opened onto it later works as before.
- **What it protects against:** a session token copied out of a browser tab or its storage, a session-restore file, a
  screenshot or a log, or obtained by another local page or by another user's process on this computer, is not enough
  to start a program or change anything in a window-started app.
- **What it does not protect against:** a process that runs as you can read your files, your processes' memory or the
  app's private reopen key, so it can get a key or start a program itself; a flaw in the page that runs script in it
  (the Content Security Policy is the guard there); and an app started in a browser.

## Private launch and local data

Normal browser dispatch receives a private temporary HTML document instead of a credential-bearing process argument.
Its bootstrap link expires after one minute and can be exchanged only once. JavaScript removes the URL fragment
before exchanging it for a separate API capability kept in memory/sessionStorage, not cookies or localStorage.
The default launch does not put that persistent capability or the bootstrap in process arguments.

Temporary launch-document cleanup is scheduled after 90 seconds. An interrupted or short-lived launcher can leave
an expired private document; its bootstrap remains expired/spent. On Windows, Unix mode bits alone do not establish
private ACLs, so keep app data in the normal private per-user locations.

The local bridge accepts its exact loopback authority and authorized same-origin actions only. Profile keys and
friend TLS signing remain in the backend, not browser storage. Appearance preferences contain no credentials.
No remote scripts, fonts or game assets are loaded. This is a local control surface, separate from a hosted
[read-only status page](running.md#status-page-appearance).

Advanced automation can use a new private file for a short-lived launch link:

```sh
re-psn-app ui --config /private/re-psn.ini --profile-dir /private/profile \
  --no-open --url-file /private/new-launch-link.txt
```

Keep that file private. Ordinary diagnostics show only the loopback base, not a launch credential. A new instance
uses the selected settings location; reopening uses the existing controller for that location.

## Install and update

App archives built from this source contain the app, its matching host component and (from v0.8.0) `re-psn-window`. Keep them together; do
not rename the component to overwrite an independent standalone server. The current `--app`/`-App` installers check
the archive against SHA256SUMS and require the app and host members (the window is optional). Older app archives without `re-psn-host` are refused.
The historical pinned installer examples for older releases describe those older scripts, not this paired update path.

Stop the app and its host before updating. All executables are staged first; reported replacement failures trigger
best-effort rollback. **Several flat files are not a crash-atomic update.** If rollback fails, the installer preserves
recovery files and a lock and reports their location. Inspect/recover manually; do not blindly remove a stale lock.
Metadata and optional PATH changes are separate, so the entire installer is not transactional. It never starts,
stops or kills a process for you. A separately installed `re-psn` is preserved.

## Platform evidence

Windows-amd64 and Linux-amd64/arm64 binaries are built. The Windows app uses a GUI subsystem for normal browser
launch; terminal development can use a console build. Linux synthetic browser, owned-host and SDK workflows are
exercised separately from cross-builds and real-title support.

Windows PE controller/profile/SDK/reopen checks under Wine are **Wine evidence, not native Windows evidence**.
The tested Wine environment rejects the server's UDP setup with `WSAIoctl` error 10045, including outside the app
manager. Production UDP checks were retained; native Windows hosting is not established by that Wine run. Physical
Windows desktop behavior, native Windows game/runtime compatibility, ARM64 execution and hosted deployments are
not inferred from compilation or a Linux/Wine synthetic check.
