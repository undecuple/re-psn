# Operating a public server: day to day

Use this runbook after setting up your server with the [public server guide](public-server.md).

## Before opening

- Check your [firewall](running.md#firewall). Allow the game port over TCP and UDP. If you
  publish the rooms feed, expose HTTPS at the proxy and keep the backend status and admin ports private.
- Run the server as an [unprivileged service](public-server.md#run-it-as-an-unprivileged-service).
- Review the [public server settings](public-server.md#settings) for the status and admin listeners. Keep the status,
  admin read and admin write tokens distinct. For moderation, enable `-admin` on loopback, set `-admin-read-token-file`
  and set both `-admin-write-token-file` and `-admin-ban-file`. [Admin token setup](admin-api.md#tokens)
- Before the first start with moderation, create an empty ban file and give it and the write token file mode
  `0600`. Give the service permission to replace the ban file in its directory. [Ban file setup](admin-api.md#moderation-actions)

## Letting players watch your rooms

The app watches rooms without a token: it reads `/api/rooms` under the status URL a player saves, and it refuses a status
URL with a query, so `?token=` cannot be used. To let players watch, turn on `-public-rooms` (`RE_PSN_PUBLIC_ROOMS=true`,
which needs `-http`) and keep `-http-token` set. Only `/api/rooms` then answers without the token; the status page,
`/api/stats` and `/healthz` still need it, and a missing or wrong token still returns `401`. The server warns at start
when `-public-rooms` is on and the status listener is reachable from elsewhere.

Anyone who can reach `/api/rooms` sees the server version, the number of connected clients and each public room: its
ID, title communication ID, label, size, age and the online IDs of its members. It has no ping, no addresses, no
leaderboards and none of the limits or counters that `/api/stats` carries. Invite-only rooms are left out.
[Public rooms feed](api.md#public-rooms)

Leaving `-http-token` unset also lets players watch, and app builds that only read `/api/stats` need it. Do not do this on
a public server. Without a token, anyone who can reach the status listener reads the whole status page and `/api/stats`:
each member's reported ping (`rtt_ms`), the leaderboard leaders and best scores, the server's uptime, limits, title rules
and refusal and drop counters, and `/healthz`. The [fail2ban status-token jail](fail2ban.md) then has nothing to catch.

Keep the status listener (`-http`) bound to loopback and put an HTTPS reverse proxy on the same host, with a hostname you
control and a certificate for it. Forward only `GET` and `HEAD` for `/api/rooms` to the loopback status port and leave
every other path unproxied. A player saves a status URL such as `https://status.example.org`, and the app reads
`https://status.example.org/api/rooms`. The status listener has no request-rate limiter, so set one at the proxy.
Keep the admin listener private.
[Caddy example](../deploy/caddy/README.md#publishing-only-the-rooms-feed) · [nginx example](../deploy/nginx/psnr.conf)

## Finding a player

Run these commands on the server host. Set `ADMIN_URL` to the loopback admin listener URL without a trailing slash,
using an IP address or `localhost`, for example `ADMIN_URL=http://127.0.0.1:PORT` with the port from `-admin`. Over
plain HTTP the listener refuses any other host name with `403`. Replace `FILE` with the path to your admin write token
file. Keep the token in the file. The examples need bash and curl 7.55 or newer. They pass the header through a
file built by `printf`, so the token never appears in the curl command line where other local users could list it.

`GET /admin/v1/connections` needs the write token. Match the player's `online_id` and title. Use the numeric `user_id`
to kick, `address` for an address ban, or `subject` for a ban tied to a verified pass. Keep this output private.

```sh
curl -H @<(printf 'Authorization: Bearer %s\n' "$(cat FILE)") "$ADMIN_URL/admin/v1/connections"
```

## Kick

Send `POST /admin/v1/kick` with the connection's numeric `user_id`. A successful kick returns `204` and closes that
connection. The player can reconnect. Look up the player again if the request returns `404`.

```sh
curl -X POST -H @<(printf 'Authorization: Bearer %s\n' "$(cat FILE)") -H "Content-Type: application/json" \
  -d '{"user_id":42}' "$ADMIN_URL/admin/v1/kick"
```

## Ban for a day or longer

Send `POST /admin/v1/ban` with one `address` or one `subject`. Leave out `expires_in_seconds` for one day (86,400 seconds).
For a longer ban, add it as a whole number, for example `{"address":"192.0.2.42","expires_in_seconds":604800}` for
seven days. The maximum is 30 days (2,592,000 seconds). A successful ban closes matching live player connections.
Sending another ban for the same target replaces its expiry. A ban of a loopback, link-local, multicast or
unspecified address returns `400`, and a full list of 1,024 active bans returns `409`.

```sh
curl -X POST -H @<(printf 'Authorization: Bearer %s\n' "$(cat FILE)") -H "Content-Type: application/json" \
  -d '{"address":"192.0.2.42"}' "$ADMIN_URL/admin/v1/ban"
```

For an IPv6 ban, send a single address such as `2001:db8:1:2::42`. The ban covers the whole `/64` and can affect
other players on that network. Subject bans need sign-in passes. Use the `subject` from the connection list when
the player has used a verified pass.

## Unban

Send `POST /admin/v1/unban` with one `address` or one `subject`. For IPv6, give any address inside the banned `/64`.
A successful request returns `204`. The player must reconnect. A `404` means there is no matching active ban.
Send only `address` or `subject`; any other field returns `400`.

```sh
curl -X POST -H @<(printf 'Authorization: Bearer %s\n' "$(cat FILE)") -H "Content-Type: application/json" \
  -d '{"address":"192.0.2.42"}' "$ADMIN_URL/admin/v1/unban"
```

## Listing bans

`GET /admin/v1/bans` lists active bans by `kind` and `target`. `expires_in_seconds` is the time left. Use the write token.

```sh
curl -H @<(printf 'Authorization: Bearer %s\n' "$(cat FILE)") "$ADMIN_URL/admin/v1/bans"
```

## Reading the logs

Info lines cover startup and stop, each player's HELLO (and an accepted pass), reconnects, disconnects and moderation
actions (`moderation action`, with `kind` such as `kick` or `ban_address` and a short opaque `id`). Warnings include
connection or request limits, refused names, passes or status tokens, and refused admin requests. Debug lines cover room events, relay streams and UDP probes. Logs can contain online IDs
and addresses. [Logging](running.md#logging) · [Moderation logs](admin-api.md#moderation-actions)

## Watching load

`GET /api/stats` shows `clients` (open game connections, including ones that have not signed in yet), the rooms,
and the limits in force. Compare `connections_total`, `tcp_refusals` and
`udp_drops` over time to see where load and refusals are rising. `relay_bytes` counts payload carried by the relay
since startup. These totals reset on restart. [Status counters](api.md#server-state) · [UDP drop counters](udp-guardrails.md#drop-counters)

Use `GET /healthz` to check the local game TCP and UDP serving loops. `200` means both are ready. `503` means the
server is starting or stopping, or one of the loops has exited. If a status token is set, the probe needs it too.
[Health checks](restarts.md#health-endpoint)

## Upgrades and restarts

Read the [changelog](../CHANGELOG.md) before upgrading. Back up your settings, token and key files, and the ban file
if you use one. Pick a quiet time. Restarting disconnects players, closes rooms and clears leaderboards unless the server
keeps them in a score file (`-db file:PATH`). The server loads active bans from the ban file when it starts. [Health checks and restarts](restarts.md) · [Backup and upgrade](running.md#state-backup-upgrade)

## What to tell players

Share your game address, how to get a pass if you require one, and the status URL if players can watch rooms. Tell
players up front that their online IDs are visible to anyone while they are in a public room, if you publish the rooms feed.
Use the [public server checklist for players](public-server.md#what-to-tell-your-players).
