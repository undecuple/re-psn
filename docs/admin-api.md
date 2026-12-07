# Admin API (experimental)

> [!WARNING]
> Experimental. The API is off unless you start the server with `-admin`. Its format may change in a later release.

The admin API runs on a separate listener from the [status page](running.md). Operators can read aggregate server state
with the read token. Optional moderation uses a separate write token, which can also list connected players (with
their names and addresses) and active bans, and send players a notice.

## Turning it on

Bind `-admin` to a loopback socket and set `-admin-read-token-file` to the file holding the read token.

| Setting | Meaning |
|---|---|
| `-admin ADDR` (`RE_PSN_ADMIN`) | The address to listen on. Off when empty. It must not be the same as `-http`. |
| `-admin-read-token-file FILE` (`RE_PSN_ADMIN_READ_TOKEN_FILE`) | The read token. Required: no token, no admin listener. |
| `-admin-write-token-file FILE` (`RE_PSN_ADMIN_WRITE_TOKEN_FILE`) | The separate write token for moderation. Set together with `-admin-ban-file`. |
| `-admin-ban-file FILE` (`RE_PSN_ADMIN_BAN_FILE`) | The persistent ban list. Set together with `-admin-write-token-file`. |
| `-admin-tls-cert`, `-admin-tls-key` | A certificate and key. Required when `ADDR` is not loopback. TLS 1.2 or newer, HTTP/1.1 only. |

The server checks these settings at startup. It binds the loopback name to an IPv4 loopback socket and requires TLS
for wildcard addresses and other names. Both TLS files are required when TLS is enabled.

## Tokens

Each token file holds a line of at least 32 printable characters with no spaces and at least 12 distinct characters.
Generate a separate random value for each file. Use mode 0600 for both files. A read-only secret mount with mode
0400 also works for the read token. These checks apply on systems with Unix file modes. Both tokens must differ from
the status token and from each other.

Send the read token for state and the write token for moderation using the `Authorization: Bearer <token>` header.
The API reads credentials from the header. Replace the files and send `SIGHUP` to rotate the tokens. When moderation
is enabled, the same reload validates the ban file. If any file is invalid, the previous tokens and bans stay in force.

## What you can read

`GET /admin/v1/state` answers JSON, schema 1. The fields are fixed; a later version adds fields and keeps these:

```json
{"schema":1,"version":"0.9.0","uptime":"2h3m0s","relay":false,"relay_bytes":0,
 "limits":{"max_rooms":0,"max_player_rooms":8,"max_conns":4096,"max_conns_per_addr":32,"max_req_rate":200,"max_udp_rate":1000},
 "tcp_refusals":{"conns":0,"conns_per_addr":0,"req_rate":0},"udp_drops":{"...":0},
 "bans":{"count":0,"next_expiry_seconds":null},"actions_enabled":false}
```

`bans.count` counts active bans across both kinds. `bans.next_expiry_seconds` stays null for schema compatibility.
`actions_enabled` is true when both moderation files are configured. In that case, `kicks` counts completed kick
requests since startup. State carries only aggregates and the public status endpoint stays separate.

## Moderation actions

Set both moderation file options to enable actions. Create the ban file with mode 0600 before starting the server.
Start with an empty file if there are no existing bans. The server needs permission to replace it in its directory.

| Request | JSON body or response |
|---|---|
| `POST /admin/v1/kick` | `user_id` is the numeric connection ID from the game connection. |
| `POST /admin/v1/ban` | Supply either `address` (one IPv4 or IPv6 address without a port, zone or prefix length; the `/64` form is for the ban file only) or `subject` (a verified pass account). Optionally supply `expires_in_seconds`, an integer from 1 to 2592000, default 86400. |
| `GET /admin/v1/connections` | Schema 1 with up to 1024 entries in `connections`, sorted by `user_id`. `truncated` is true when more players are connected. |
| `GET /admin/v1/bans` | Schema 1 with `bans`, an array of active entries with `kind`, canonical `target` and `expires_in_seconds`, sorted by kind then target. |
| `POST /admin/v1/unban` | Supply either `address` or `subject` in the same form as for a ban. Any address in a banned IPv6 `/64` lifts that ban. |

### What an operator can see

The connection list shows each signed-in player's `user_id` for kick, `online_id` (their connected name), `subject` if
they used a verified pass, and `address` as an IP without a port (IPv4-mapped addresses appear as IPv4). It also shows
`title` (the communication ID; a connection without one is not listed), `room_id` (the lowest current room ID, or `0` if none), and
`connected_seconds` since the connection opened. Guard the write token like a password because the list exposes
player names and addresses. Both lists and the unban response carry `Cache-Control: no-store`.

POST actions return `204` on success and `400` for an invalid body. A kick uses the normal disconnect path. It returns
`404` if the connection is gone. An IPv4 address ban matches that exact address, including its IPv4-mapped spelling. An
IPv6 address ban covers the whole `/64` of the address you give, because the server counts one IPv6 `/64` as one source
for its connection limits; it can affect everyone on that network. A ban of an unspecified (`0.0.0.0`, `::`), loopback,
multicast or link-local address, in any IPv4-mapped spelling, returns `400`, so a ban cannot lock out local players or a
local proxy (a hand-edited ban file is not checked for this). Subject bans apply when the server verifies a sign-in pass.
A successful ban closes matching live player connections and replaces the expiry of any existing ban on the same target.
Under `-require-pass connect` a connection is not a listed player until its sign-in (AUTH) is accepted, so a ban does not
close one that is still waiting to sign in. That connection is refused at AUTH instead, with the same reply as a banned
account, and is closed after the usual 3 refused sign-ins, not at once; a new connection from a banned address is closed at once. A full list
of 1024 active entries returns `409` for a new target. An unban returns `404` if no active ban matches. Players must
reconnect themselves after a ban is lifted. A body over 4 KiB returns `413`.

The token files and the ban file are checked with the mode of the file they point to, so a symbolic link to a
regular 0600 file is accepted; saving the ban list replaces such a link with a regular file.

The private ban file has one record per line with three space-separated fields: kind (`address` or `subject`), canonical
target and expiry as Unix seconds. An address target is an IPv4 address or an IPv6 `/64` written as its network prefix,
for example `2001:db8:1:2::/64`. The server atomically replaces the file when it saves a ban or unban, reads it on
startup and reloads it on `SIGHUP`. Expired records are ignored. Action logs include the kind and a short opaque ID.

## Notices

With moderation enabled, the write token can also send every player a short notice, for example before a restart:

```sh
curl -sS -H "Authorization: Bearer $(cat write.token)" -H 'Content-Type: application/json' \
  -d '{"text":"Server restarting in 5 minutes for an update","seconds":300}' http://127.0.0.1:9000/admin/v1/notice
```

| Request | JSON body or response |
|---|---|
| `POST /admin/v1/notice` | `text`: 1 to 200 bytes of UTF-8, printable characters only (no line breaks, tabs, other control or format characters, or spaces other than the plain space). `seconds`: optional, an integer from 0 to 86400, how long until you expect to stop the server; 0 or absent means no time. The answer is `200` with `{"schema":1,"sent":N}`, the number of players it was sent to. |

The server sends the notice at once to every signed-in player whose client asked for notices; an older client never
asks and is sent nothing, so `sent` can be lower than the number of players. It keeps the latest notice until the stop
time, or for 10 minutes without one, and sends it to a player who asks in that time. A new notice replaces the old
one; there is no way to withdraw a notice except to send another. The notice does not stop the server: stop it as
usual when the time comes, and on that clean stop the server sends its own `Server stopping` notice first (see
[running.md](running.md#stopping-and-replacing)). The log line `notice sent` gives the text's length in bytes, the
seconds and the player count, never the text. A text or `seconds` outside the rules, an unknown field or a body that
is not one JSON object gets `400`; a read token gets `403`, a method other than `POST` `405`. The wire format is in
[protocol.md](protocol.md#66-notice-0xa9).

## How it refuses

- A request without a recognized token gets the same `401` for any path. The read token can use `GET` or `HEAD` for
  state. The write token can use the methods in the moderation table when moderation is enabled. A read token gets
  `403` on the connections, bans, unban and notice paths when enabled. With moderation off, a read token gets `404` on `GET`
  and `HEAD` and `403` on `POST` for those paths.
- A failure costs the client a growing delay (100 ms, doubling, up to 5 s) before the answer, keyed by IPv4 address or IPv6
  `/64`, in a table of fixed size. With no `Origin` header and an acceptable `Host`, a recognized token is never delayed
  or counted as a failure. On the connections, bans, unban and notice paths, an unsupported method with the write token gets
  `405`. Other refusals for token scope or method get `403`.
- Each refusal writes one log line with the socket's remote address and a fixed reason, and nothing the client wrote:

  This is the line to match with [fail2ban](fail2ban.md); the address is never taken from a header. There is one line per
  refused request with no rate limit of its own, so a flood writes a line per request: let fail2ban or the log pipeline
  absorb it.
- Matching is on the token only; the `Bearer` scheme is case-insensitive. A request with an `Origin` header (or a bad `Host`) is refused with `403` even with the right token, and the refusal is logged and counted like any other, and over plain HTTP the `Host` header
  must be an IP address or `localhost` (this stops a web page from reaching the API through a rebound name). No CORS header is sent.
- Limits: 32 concurrent connections, and at most 8 of them from one source (an IPv4 address or an IPv6 `/64`); a connection
  over a limit is closed at once, so one address cannot fill the cap. A refused request closes its connection, but a refusal
  can be delayed by up to 5 s first, so a few addresses together can still keep the cap full. On a loopback listener
  (an SSH forward) every local process and every forwarded request share one source, so another local user can block
  access to the loopback listener. A web page open in the admin's browser can also send requests with an `Origin` header to the
  listener; each is refused and counted against the admin's own address, and while it is delayed it holds one of that
  address's 8 slots (a request with the right token, no `Origin` and an acceptable `Host` is never delayed). Do not expose the port to the internet without a firewall in front. Also 5 s to send headers, 10 s
  to read or write, 8 KiB of headers and 4 KiB of body.

## Reaching it safely

Keep the admin port off the public interface: bind it to loopback and reach it through an SSH forward or a WireGuard
tunnel, or give it a certificate and put a firewall in front. A token is a password for the server's state; use a
different one from the status page's. Over an SSH forward every request arrives from one source, so everyone who can use
the tunnel shares one source's 8 connections and one failure counter; that is fine for a tunnel only you use.
