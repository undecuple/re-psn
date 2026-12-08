# re-psn documentation

An index of the pages in this folder and the READMEs in the other folders, grouped by what you want to do. re-psn has
no account of its own. Players and operators choose which servers to use; the project runs one public server,
[re:psn official](https://re-psn.undecuple.com/). The [project README](../README.md) has the overview.

## Play and connect

- [Connecting players](connecting.md): the ways players can reach a server (one LAN, port forward, public address, VPN, reverse proxy).
- [Servers you can try](servers.md) lists addresses that operators share for players to add by hand.
- [Optional desktop client](client-ui.md): run `re-psn-app` to open the Windows/Linux client in its own window when `re-psn-window` is installed beside it, otherwise in your browser.
- [Desktop app](../app/README.md): the optional app for Play, Host or Both, local trophies and authenticated friends.
- [Features](features.md): what re-psn does today and what is planned, with the evidence for each row.

## Host a server

- [Running the server](running.md): how to build and run it, its flags and environment variables, ports, logging and state.
- [Installing with the scripts](installing.md): two optional scripts that install the server, or with `--app` / `-App` the desktop app, from a GitHub release.
- [Running in a container](../docker/README.md): build the image and run it with Docker or Podman.
- [Deployment examples](../deploy/README.md): a settings file, a systemd unit, and Traefik, nginx, HAProxy and Caddy configs.
- [Running a server that the internet can reach](public-server.md): recommended settings for a server open to the internet.
- [Docker Compose for a public server](public-compose.md): the compose file for a server open to the internet, and why each setting is there.
- [Health checks and restarts](restarts.md): the health endpoint and shutdown behavior.
- [UDP rate limits and drop counters](udp-guardrails.md): the packet allowance per UDP source and its counters.
- [fail2ban for the status page](fail2ban.md): an optional example that blocks sources of refused status-page tokens.
- [Running re-psn beside a title's own server](side-service.md): using re-psn as a side service for the platform layer.

## Develop

- [Add re-psn to a ps3recomp port](recomp-quickstart.md): the one-page start for a ps3recomp port: launcher settings, the title's ID, two local instances, what the bridge maps and its limits.
- [Developer guide](developers.md): set up a checkout, add a feature, regenerate files and send a pull request.
- [Requesting a title](title-requests.md): what compatibility means here and what to send to ask for a game to be checked.
- [Integrating re-psn into a recompiled game](integrating.md): choose an integration path for your port.
- [Write your own runtime adapter](runtime-adapter.md): for a port without ps3recomp's NP modules: the worker thread, queues, connecting, mapping, errors, peer transport and shutdown, with a tested example.
- [Client quick start](sdk.md): build the C client with make or CMake, or use the single-file Python client.
- [SDK guide (C client)](sdk-guide.md): a detailed, code-first guide to the C client, the Python client and the local trophy SDK: connection, rooms, pushes, scores, NAT traversal, the relay, testing and a checklist.
- [Protocol guide](api.md): how game clients talk to the server over TCP, message by message, with advice.
- [Protocol specification](protocol.md): the reference for writing a second client or server: byte layouts, state machine, error codes, limits.
- [Architecture](architecture.md): the server, the C client, the relay and how the parts fit.
- [Code map](code-map.md): where things live: the layers and modules of the server, clients, app, site and CI, the main flows, entry points and which test runs where.
- [App framework API](app-framework-api.md): the Go package for an app-owned trophy store, identities and friends.
- [Desktop profiles, trophies and authenticated friends](app-framework.md): how the desktop app uses that framework.
- [Admin API](admin-api.md): an experimental second HTTP listener that reads the server's state, with optional kick and ban actions behind a separate write token.
- [Medius scope and candidate profile](medius-scope.md): a scope and evidence record, not an implementation.

## Operate

- [Operating a public server](operating.md) covers room watching, moderation, logs and restarts.
- [Running the server](running.md): the flags, ports and firewall rules.
- [Admin API](admin-api.md): read the server's state from another machine, and optionally kick or ban players.
- [Health checks and restarts](restarts.md): supervising the server process.

## Maintain

- [Releasing](releasing.md): how a maintainer cuts a pre-release and what is checked on the way.
- [Local loopback checks](testing.md): run the native C client and Go app client against temporary servers.
- [NAT lab](../lab/README.md): reproduces players behind NAT routers in Docker, on one machine.
- [Project website and terminal view](website.md): how the project website presents the same documentation.

## Reference

- [Protocol](api.md): the game protocol, message by message.
- [Features](features.md): the full list of features and their status.
- [Medius scope and candidate profile](medius-scope.md): the candidate titles and what is recorded about each.
