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
