# Servers you can try

No servers are listed yet.

Operators add their own servers to this page by pull request. Players copy the details by hand. The app never fetches
this list or any server list. You choose which servers to add. Listing a server is no endorsement, and entries have no rank.

re-psn is fan work and has no affiliation with Sony. It has no account of its own. A server may require a sign-in pass.

## Add a server in the app

On **Play**, go to **Saved servers**. Enter the name, paste the game server address in **Game server** and paste the
HTTPS status URL in **Optional status URL** if the entry has one. Click **Add server**, then **Check** on its row to
see if the server answers.

If the entry has a status URL over HTTPS (plain HTTP works only for an address on your local network), you can check
**Show this server's rooms** when you add or edit the entry. The app then reads the server's public rooms feed, which
lists the online IDs of players in public rooms. The box starts unchecked and the
choice is yours.

## A link that adds your server

Operators can put a link on their website that opens the re-psn app with **Add server** filled in:

```text
re-psn://add?server=play.example.org&port=36100&name=Example%20server
```

| Setting | Meaning |
|---|---|
| `server` | Required. A host name (letters, digits, dots and hyphens, ending in a label that starts with a letter) or an IPv4 or IPv6 address, with no port in it. |
| `port` | Optional, 1 to 65535. Leave it out for 36100. |
| `name` | Optional, up to 64 printable characters, percent-encoded. Without it the app uses the host. |

Use exactly these names, each once, and nothing else: the app refuses any link with another action, setting, path or
fragment, and opens with a note that the link was refused. The link fills in the form only. The player still presses **Add server**, and can then check the server. A status
URL is never taken from a link: players add one by hand if you give it to them. Players need the app installed with its link
handler ([Add-server links](../app/README.md#add-server-links)); give the plain address too for everyone else.

## A link that opens a room

A room list on your website can give each room a Join link:

```text
re-psn://join?server=play.example.org:36100&title=NPWR00860_00&room=42
```

| Setting | Meaning |
|---|---|
| `server` | Required. `HOST` or `HOST:PORT`, with the host rules above; an IPv6 address with a port goes in brackets. No port means 36100. |
| `title` | Required. The room's title communication ID: 1 to 12 letters, digits, `-` or `_`. |
| `room` | Required. The room ID as your status page lists it: 1 to 18446744073709551615, no leading zero. |

The app opens Play with that server, title and room preselected and says so; the player presses **Save & check server** to
see the room. The link never starts anything. If the player has set a program for a saved game with that title, the
panel offers **Play**, which starts it with `PSNR_SERVER`, `PSNR_TITLE` and `PSNR_ROOM` once the player has saved your
server; otherwise the player starts the game with your server in its connection settings and picks the room there. The same strict rules apply (no other settings, each once, at most 2048
bytes), and a link that breaks them opens the app with a note that it was refused. Details:
[Join links](../app/README.md#join-links).

## Add or update a listing

Use one block per server with these fields.

| Field | What to write |
|---|---|
| Name | The name you give your server |
| Game server address | The address players use, in `host:port` form |
| HTTPS status URL (optional) | The URL players paste into the app so they can watch your rooms. The app reads `<URL>/api/rooms`, which answers without a token only when the server runs with `-public-rooms`. |
| Games or titles allowed | The names or title IDs you allow |
| Sign-in | `open`, `pass` (a pass is needed to connect) or `pass for relay` (anyone can play; the relay needs a pass) |
| Relay | `on` or `off` |
| Rules | A link to your rules |
| Abuse contact | How to report abuse to you |
| Region (optional) | The region the server is in |
| Date added | The date the entry was added, in `YYYY-MM-DD` form |

Add or edit only your own entry. Any status URL you list must use HTTPS and serve `<URL>/api/rooms`: turn on
`-public-rooms` and keep `-http-token` set for the rest of the status listener
([Letting players watch your rooms](operating.md#letting-players-watch-your-rooms)). Your game server
address must answer a **Check** from the app. Maintainers check entries by hand and remove ones that have not answered
for 30 days.

See [What to tell your players](public-server.md#what-to-tell-your-players) when writing your rules and connection details.
