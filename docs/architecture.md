# Architecture

![Architecture overview](architecture.svg)

luanti-hosting runs Luanti servers on docker hosts that admins bring themselves. It consists of
three programs, built from one Go module into three images:

| component | runs on | role |
|---|---|---|
| **manager** (`cmd/manager`, `manager/`) | one host, with PostgreSQL | web UI, user and admin API, source of the desired state for every agent and relay, DNS |
| **agent** (`cmd/agent`, `agent/`, `relayclient/`) | every node (an admin's docker host) | runs the servers' containers, among them one **relay-client** per server (the same image) that holds the server's tunnel to the relay |
| **relay** (`cmd/relay`, `relay/`) | a host with a public IP, next to Traefik | the only public entry point: forwards game traffic (UDP) and mtui (HTTPS) through the tunnel to the node |

Shared packages:
- `agentapi/`: the REST DTOs and protocol versions of the manager ↔ agent and manager ↔ relay APIs.
  The three binaries share it, so the contract cannot drift.
- `tunnelproto/`: the wire format of the node ↔ relay tunnel (versions by ALPN, claims, stream
  headers, UDP datagram layout and MAC, self-signed certificates, fingerprint pinning).
- `selfupdate/`: replaces the agent's or relay's container with a newer image through a helper
  container, with rollback (see [Updates](#updates)).

## Principles

- **Pull, not push.** Agents and relays open only outbound connections. They register once, then
  poll the manager for a declarative desired state and report status. The manager holds no SSH keys
  and never connects to a node. Desired state is idempotent: an agent or relay can restart at any
  time and converges again. A change bumps a revision, and the heartbeat response carries it, so
  changes are picked up quickly. Updates work the same way: the manager names a version, and agents
  and relays replace their own containers.
- **Every node is behind a relay.** Players and browsers never connect to a node. Nodes publish no
  ports, so they can sit behind NAT, carrier-grade NAT or a closed firewall. Each server's
  relay-client dials out to the node's relay, and all traffic comes back through that tunnel. The
  agent itself is not in the data path, so it can restart or update while players play.
- **Roles.** ADMIN registers and manages nodes and relays and sees all servers and users. USER
  creates, changes and deletes only their own servers, on one of the admin-provided nodes (or auto).
  Users cannot own nodes or relays.
- **The agent owns the engine; mtui is a tool.** The agent creates and runs the Luanti engine
  container (image, config, restarts). mtui runs next to it as a view and admin tool: it installs the
  game and mods and talks to the running engine through its companion mod, but never starts, stops or
  upgrades the engine and has no docker socket.

## Manager

A Go binary with an embedded Vue 3 SPA (`manager/public`, built by Vite) and PostgreSQL.

- **User API** (`/api/...`, cookie JWT): login and registration, CRUD on the user's own servers and
  their status, an mtui admin-login link per server (see [mtui admin login](#mtui-admin-login)),
  and a read-only list of selectable nodes (`GET /api/nodes`: id, name, alias, online,
  free capacity). Users see no relay details.
- **Admin API** (`/api/admin/...`, role ADMIN, checked against the database on every request so a
  demoted admin loses access right away): users, node and relay CRUD, moving a node to another
  relay, token rotation, install commands, health, all servers, the global agent and relay versions
  (`/api/admin/updates`).
- **Agent API** (`/api/agent/v1/...`) and **relay API** (`/api/relay/v1/...`): bearer tokens, see
  [Protocols](#protocols). Credentials are kept separately, and these routes never accept cookies.
- **Background loop:** marks nodes and relays OFFLINE after 60 s without a heartbeat, and reconciles
  DNS every 5 minutes and right after a change. There is no job worker: long work happens on the
  agent.
- **DNS** (`manager/dns`): a `Provider` interface (`List`, `Ensure`, `Delete`) with a Hetzner
  implementation (hcloud-go, Cloud API zones) and a `none` implementation. Each relay gets A/AAAA
  `{relay}.relay{SERVER_DOMAIN_SUFFIX}`, each server a CNAME `{dns_name}{SERVER_DOMAIN_SUFFIX}` to
  its relay. Nodes get no records. Records the manager creates carry the label
  `managed-by=luanti-hosting`, and only those are ever listed or changed, so hand-made records in the
  zone are safe. Reconciling is a diff of desired against listed records, so it also cleans up after
  changes made while the manager was down. With `none`, an admin points a wildcard at the relay by
  hand. Without `SERVER_DOMAIN_SUFFIX` no records are managed, the game address is the relay's IP,
  and mtui is unreachable (Traefik routes by name and needs one for its certificate).

### Authentication

- JWT claims `{user_id, name, role}`, HS256 with `JWT_KEY`, in an HttpOnly SameSite=Lax cookie (Lax
  for the OAuth redirect flow). The session refreshes on `GET /api/login`.
- Local login with bcrypt, registration behind a captcha.
- GitHub, Discord and ContentDB OAuth via `luanti-golang/oauth`, each enabled only when its env vars
  are set. The callback `/oauth_callback/{provider}` finds or auto-registers the user, with suffixes
  on name clashes.
- `ADMIN_USERS=name1,name2` promotes matching users at login (bootstrapping the first admin).

### mtui admin login

Each server has an admin (`server.admin`, by default the user's name), who is the in-game admin
(`name =` in `minetest.conf`) and mtui's admin:

- **Provisioning:** the agent starts mtui with `ADMIN_USER={admin}`. mtui creates that user with a
  random password and the admin privileges on every start (an existing user keeps their password
  and only gains missing privileges). So the auth database is never empty once mtui is reachable,
  and mtui's onboarding, which hands admin to the first visitor of an empty server, stays closed.
- **Login:** "Open mtui as admin" calls `POST /api/servers/{id}/mtui-login` (owner or admin, audit
  log `server_mtui_login`). The manager signs a JWT with the server's `jwt_key`:
  `{sub: admin, purpose: "loginadmin", iat, exp: iat + 2 min, jti}`, HS256, and returns
  `https://{fqdn}/api/loginadmin/{admin}?token=…`. The browser opens it; mtui checks the signature,
  `purpose`, `sub`, a lifetime of at most 5 minutes (1 minute leeway for clock skew) and that the
  `jti` is unused, then sets its session cookie on its own domain. The `jwt_key` itself never leaves
  the manager and the agent; a leaked link is good for one login within 2 minutes. mtui rejects
  tokens with a `purpose` as sessions, so a login token is not a session either.
- To log in without the manager (e.g. a password manager), the admin sets a password in mtui.
- Needs an mtui release with `ADMIN_USER` and `?token=`; older ones ignore the variable and answer
  the link with 401.

### Data model

PostgreSQL, uuid `varchar(36)` ids, unix `bigint` timestamps. Migrations are embedded
(`manager/db/migrations`) and run with golang-migrate.

| table | key columns |
|---|---|
| `user` | id, name (unique), hash, type (LOCAL/GITHUB/DISCORD/CDB), external_id, role (USER/ADMIN), mail, created, lastlogin |
| `node` | id, name, alias, state (CREATED/ONLINE/OFFLINE/DISABLED), token and registration token hashes, registration_expires, ipv4/ipv6 (where the agent's calls come from, informational), agent_version, docker_version, last_seen, max_servers, desired_revision, revision_applied, relay_id (not null), tunnel_cert_fingerprint, tunnel status and traffic, agent_image, agent_version_override, update_state, update_message |
| `relay` | id, name, alias, state, token and registration token hashes, public_ipv4, public_ipv6, relay_version, last_seen, tunnel_port, tunnel_cert_fingerprint, port_range_start/end, desired_revision, revision_applied, relay_image, relay_version_override, update_state, update_message |
| `setting` | key, value: runtime settings, so far the global `agent_version` and `relay_version` |
| `server` | id, user_id, node_id, relay_id (not null), name, dns_name (unique), port, engine_version, ui_version, jwt_key, mtui_mod_key, admin, state (CREATED/PROVISIONING/SETUP/RUNNING/ERROR/REMOVING/REMOVED), status_message, purge_data, engine/ui state and image, relay_state, relay_message |
| `audit_log` | id, user_id, node_id, server_id, type, message, timestamp |

- **Revisions:** every change that affects a node runs in one transaction that also increments
  `node.desired_revision`; a change that affects a relay (a node created, moved, disabled or removed,
  a server created or deleted, a new tunnel certificate fingerprint) increments the relay's too.
- **Ports:** a server's `port` is its public UDP port on the relay, allocated as the lowest free
  port in the relay's range and enforced by a unique `(relay_id, port)` constraint. Several nodes
  share one relay, so `server.relay_id` is a copy of the node's relay, set on create and on a move.
  The engine listens on the same port inside its own container; mtui always listens on 8080.
- **Placement:** the user picks a node (ONLINE or OFFLINE), or the manager picks the ONLINE node with
  the fewest servers below `max_servers`. The node's relay must have registered, not be disabled and
  have a free port. `max_servers = 0` drains a node. Capacity and port are checked under row locks on
  the node, then the relay.
- **Removal:** a server goes to REMOVING (ABSENT in the desired state) and keeps its port until the
  agent reports REMOVED; then the row is deleted. An admin can *forget* a server whose node is gone
  for good.
- **Public address:** `{fqdn}:{port}` for the game, `https://{fqdn}/` for mtui, both on the relay,
  computed in one place (`manager/core`).

## Agent

Runs as a docker container on each node:

```
docker run -d --name luanti-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock -v /data:/data \
  -e MANAGER_URL=https://hosting.example -e AGENT_ID=<id> -e AGENT_TOKEN=<reg-token> \
  ghcr.io/<org>/luanti-hosting-agent:<version>
```

The manager shows this command when an admin creates a node. The agent uses the docker SDK
(`github.com/moby/moby/client`), not the compose CLI.

- **Lifecycle:** registers on first start and saves its secret to `/data/agent/credentials.json`
  (skipping registration when the file exists). Then two loops: a heartbeat every 15 s (versions,
  free disk, managed containers, tunnel certificate fingerprint, tunnel status) and a reconcile loop
  that polls the desired state every 10 s, or immediately when the revision changes. The tunnel
  status sums up the relay-clients' `status.json`: connected while every server's relay-client is
  connected and has written its status in the last 45 s.
- **Tunnel certificate:** the agent creates the node's key on first start
  (`/data/agent/tunnel.key`) and reports its fingerprint; it never opens a tunnel itself.
- **Node bootstrap** (idempotent, part of reconcile): creates the docker network `luanti` (IPv6
  where possible), on which every server's containers reach each other by name. The agent itself
  does not join it. It also finds the image of the relay-clients: `RELAY_CLIENT_IMAGE`, or else the
  image id (`sha256:…`) of its own container (`AGENT_CONTAINER`, default its hostname). An id is
  present locally and cannot drift like a tag; until the image is known, servers report
  `ERROR("relay-client image unknown: set RELAY_CLIENT_IMAGE")`.
- **Per server** (labels `luanti-hosting.server-id={id}`, `luanti-hosting.managed=true`):
  - **Files:** `/data/servers/{id}/world/`, owned by uid 30000 (the engine image's user), with a
    templated `minetest.conf` (server name, admin, `server_address = {fqdn}`, the mtui mod settings)
    and a `world.mt` (sqlite backends, `gameid = game`), each written only if missing. mtui installs
    the game into `world/game` and mods into `world/worldmods`; the engine loads `world/game` as the
    world's embedded game.
  - **`engine-{shortid}`:** `ghcr.io/luanti-org/luanti:{engine_version}`, runs
    `--world /world --config /world/minetest.conf --port {port} --logfile /world/debug.txt`, mounts
    only the world dir, restart policy `unless-stopped`, publishes nothing. It is created only once
    `world/game/game.conf` exists; until then the server is `SETUP` ("install a game in mtui"), so a
    fresh server does not crash-loop.
  - **`mtui-{shortid}`:** `ghcr.io/luanti-golang/mtui:{ui_version}`, runs as `30000:30000` so files
    it writes stay writable for the engine, mounts the world dir, no docker socket, publishes nothing,
    `COOKIE_SECURE=true`, `ADMIN_USER={admin}` (see [mtui admin login](#mtui-admin-login)). It installs its companion mod (`INSTALL_MTUI_MOD=true`) and the game from
    `PROVISION_GAME` (default minetest_game) on first start. The mod reaches mtui at
    `http://mtui-{shortid}:8080`; the agent writes that URL, the shared key (`mtui_mod_key`) and
    `secure.http_mods` into `minetest.conf`.
  - **`relay-client-{shortid}`:** the agent image with the command `relay-client`, on the `luanti`
    network. It mounts `/data/servers/{id}/relay-client/` at `/relay-client` and the node's
    `tunnel.key` read-only, and gets no docker socket and no manager credentials. The agent writes
    `desired.json` there (`{server_id, relay: {endpoint, cert_fingerprint}, engine, ui}`, only when
    it changed, atomically); the relay-client polls it every 2 s and keeps one tunnel to the relay
    for its server (see [Tunnel](#tunnel)), proxying HTTP streams to `mtui-{shortid}:8080` and UDP
    sessions to `engine-{shortid}:{port}`. It writes `status.json` (`{connected, since, error,
    updated}`) on change and every 15 s. It is created right after mtui, before the engine exists,
    so mtui is reachable during `SETUP`. Without a relay in the desired state it keeps its tunnel
    closed.
  - **Upgrades:** each container carries a hash of its spec (label `luanti-hosting.spec`). A changed
    spec pulls the new image first and then recreates the container, so an image that cannot be
    pulled leaves the old one running. The world stays on disk. A container stopped by hand is
    started again. The relay-client's hash takes `relay-client-rev-{relayclient.Revision}` in place
    of its image, so a new agent image alone does not recreate it (see [Updates](#updates)); the
    node's certificate fingerprint is part of its spec, so a new key does.
  - **Restarting from mtui:** mtui asks the engine to shut down through the mod and docker's restart
    policy brings it back.
- **Removal:** stops and removes the server's containers, its relay-client included. With `purge_data` the world dir is
  deleted, otherwise moved to `/data/trash/{id}-{ts}`.
- **Status:** `SETUP`, `RUNNING`, `STARTING`, `ERROR(msg)` or `REMOVED`, derived from the engine
  container (state, exit code, restart count). mtui's state is reported separately, so a broken mtui
  does not mark the game server as down.
- **Proxies:** `http_proxy`/`https_proxy`/`no_proxy` (both cases) are passed on to the engine and
  mtui; the engine gets `mtui-{shortid}` appended to `no_proxy`. The relay-client opens only raw TCP
  and UDP connections and gets none, so a proxy change does not recreate it.
- **Self-update:** a third loop asks the manager every minute which version to run and replaces the
  agent's own container through a helper (see [Updates](#updates)). The engines, mtuis and
  relay-clients keep running, and so does game traffic. `SELF_UPDATE=false` turns it off.

## Relay

A Go program deployed as a docker compose stack with Traefik, both with `network_mode: host`
(publishing a thousand UDP ports through docker's port mapping is slow and fragile), and an update
sidecar. The manager generates the compose file when an admin creates a relay; it contains the
relay's credentials, Traefik's static config (entrypoints, HTTP→HTTPS redirect, ACME HTTP challenge,
HTTP provider) and the updater.

**Public ports:** `UDP {port_range}` (game traffic; at most 500 ports, a relay from before
that cap keeps its wider range and may only shrink it), `TCP+UDP 7400` (tunnel), `TCP 80/443`
(Traefik). Internal only: the HTTP proxy on `127.0.0.1:7480` and the Traefik provider on
`127.0.0.1:7481`.

- **Lifecycle:** like the agent: register, save the secret to `/data/relay/credentials.json`, then
  heartbeat and reconcile loops. If the manager is unreachable it keeps working on the last state it
  received.
- **UDP forwarding:** one listener per server port. Per player address (`ip:port`) the relay keeps a
  session with an id; datagrams go to the agent as `{server, session, payload}` and replies go back
  from the same public port. Sessions expire after 120 s without traffic.
- **HTTP forwarding:** Traefik terminates TLS for `https://{fqdn}/` and passes plain HTTP to the
  relay, a `httputil.ReverseProxy` whose transport opens a yamux stream to the right agent instead of
  a TCP connection. It keeps `X-Forwarded-*` headers and supports WebSocket upgrades. An unknown
  `Host` or a disconnected node returns 502.
- **Instructing Traefik:** the relay serves Traefik's dynamic config (polled every 5 s): one router
  per server, rule `Host({fqdn})`, entrypoint `websecure`, the ACME resolver, the relay's HTTP
  listener as service. Traefik obtains and renews the certificates.
- **An existing Traefik** (one that already owns ports 80/443) can take the bundled one's place, see
  [Relay behind an existing Traefik](#relay-behind-an-existing-traefik). With a Traefik in docker,
  the relay can also join its docker network and publish its ports, see
  [Relay on Traefik's docker network](#relay-on-traefiks-docker-network).
- **Status:** per node whether any of its tunnels is connected, since when (the oldest), and bytes
  transferred over all of them; per route
  OK or `ERROR(msg)` (e.g. a port already taken on the host).
- **Updater** (`relay updater`, the same image): the relay faces the internet, so it gets no docker
  socket. The updater has the socket, but no network (`network_mode: none`) and no credentials. They
  share `/data/relay/update/`: the relay asks the manager for its version every minute and writes it
  to `desired.json`; the updater replaces the relay's container when it differs (see
  [Updates](#updates)), then its own, and writes `status.json` (image, update state), which the
  relay reports in its heartbeat. It finds the relay as the service `relay` of its own compose
  project, or by `RELAY_CONTAINER`. Traefik is not updated automatically.

### Relay behind an existing Traefik

The relay also writes its dynamic config to `TRAEFIK_FILE` when that is set, for the file provider
of a Traefik that is already on the host (`providers.file.directory` with `watch=true`). It replaces
the file atomically through a hidden temporary file, writes it on the first reconcile after a start
(the routers of the last run stay until then) and on every change, and reports a failed write as
`ERROR` on the servers with mtui, retrying on each reconcile. The content is JSON, which is valid
YAML; the name must end in `.yml` or `.yaml`, the only files Traefik's file provider reads.

The routers are named `server-{id}@file` and the service `relay@file`. `TRAEFIK_ENTRYPOINT` and
`TRAEFIK_CERTRESOLVER` name the existing Traefik's TLS entrypoint and ACME resolver; an empty
resolver enables TLS without one (a wildcard certificate Traefik already has). HTTP→HTTPS redirects
are left to the existing Traefik. `TRAEFIK_BACKEND_URL` is where that Traefik reaches the relay's
HTTP listener.

The manager generates this setup when "Use a Traefik already running on the relay host" is
checked on create or token rotation (`external_traefik` with `traefik_dynamic_dir`,
`traefik_entrypoint`, `traefik_certresolver` and `traefik_network` = host|bridge|docker in the request; like
`acme_email`, they only shape the compose file and are not stored). It leaves the `traefik` service
out, needs no ACME email and changes the relay like this:

```yaml
  relay:
    # ... as generated
    volumes: ["/data/relay:/data/relay", "/etc/traefik/dynamic:/traefik-dynamic"]
    environment:
      # ... as generated
      TRAEFIK_FILE: /traefik-dynamic/luanti-relay-{name}.yml
      TRAEFIK_ENTRYPOINT: https          # the existing Traefik's TLS entrypoint
      TRAEFIK_CERTRESOLVER: letsencrypt  # its ACME resolver, or "" for no resolver
      # with traefik_network bridge, for a Traefik on a docker bridge network:
      HTTP_LISTEN: 172.17.0.1:7480
      TRAEFIK_BACKEND_URL: http://host.docker.internal:7480
```

A Traefik on a bridge network then needs `extra_hosts: ["host.docker.internal:host-gateway"]`.
Mount the directory, not the file: a bind-mounted file loses Traefik's watch when the relay
replaces it. The HTTP listener must not be reachable from the internet: it serves mtui without TLS
and passes on the `X-Forwarded-*` headers it receives. Bind it to loopback or the bridge address,
never to `0.0.0.0` without a firewall. The relay keeps serving the HTTP provider endpoint on
`TRAEFIK_LISTEN`, which is unused in this setup.

### Relay on Traefik's docker network

With `traefik_network` = `docker`, the relay leaves the host network and joins the existing
Traefik's docker network (`traefik_docker_network`, declared `external`) under the alias
`luanti-relay-{name}`. Traefik reaches it by that name. The relay publishes the tunnel port (TCP and
UDP) and the game ports in `published_udp_ports`. That is a list such as `30000-30019,30100`, by
default the whole port range, all within the range. The range's cap of 500 ports keeps the cost of
publishing (NAT rules and possibly a docker-proxy process per port) bounded; a relay from before the
cap still publishes at most 500. The manager checks the list and writes it in compact form:

```yaml
  relay:
    # ... as generated, without network_mode
    networks:
      traefik:
        aliases: ["luanti-relay-{name}"]
    ports: ["7400:7400/tcp", "7400:7400/udp", "30000-30019:30000-30019/udp"]
    environment:
      # ... as generated, with TRAEFIK_FILE, TRAEFIK_ENTRYPOINT and TRAEFIK_CERTRESOLVER
      HTTP_LISTEN: ":7480"                                 # not published
      TRAEFIK_BACKEND_URL: http://luanti-relay-{name}:7480
      PUBLISHED_UDP_PORTS: 30000-30019
      PUBLISHED_TUNNEL_PORT: "7400"
networks:
  traefik:
    external: true
    name: proxy
```

The compose options are not stored, so the manager still assigns ports from the whole range and
the range or tunnel port can change after the file was generated. The relay checks this itself:
it opens no listener for a route outside `PUBLISHED_UDP_PORTS` and reports the route as `ERROR`
("not published by the relay's compose file"). When the desired tunnel port differs from
`PUBLISHED_TUNNEL_PORT`, it keeps the published port open and reports every route as `ERROR`. A
token rotation with the new options produces a matching file.

- The network must not be `internal`: the relay needs outbound access to the manager.
- Every container on that network can reach the plain HTTP listener on port 7480 (see above).
- External IPv4 traffic reaches published ports through docker's DNAT and keeps the player's
  source address. On a network without IPv6, the IPv6 discovery finds nothing and the relay gets
  no AAAA record.
- The updater keeps the port bindings and network aliases when it replaces the relay container.

## Tunnel

Each server's relay-client dials the relay's tunnel port and keeps the connection open, reconnecting
with backoff. All relay-clients of a node present the node's certificate, so one node holds one
tunnel per server.

- **Versions:** negotiated through TLS ALPN. The relay offers `lht/2` and `lht/1`. A relay-client
  offers `lht/2` and, after the hello, writes a **claim**: `version(1) count(1) [len(1)
  server_id]...`, one id for its server. The relay accepts it only if every claimed server is routed
  to that node in its desired state (a UDP or HTTP route) and answers with one result byte; a
  rejected claim closes the connection. A client that offers nothing (an agent from before
  relay-clients) gets v1: one tunnel that serves the whole node. A relay-client whose relay offers
  no protocol (a relay from before v2) reports `relay too old for relay-client (tunnel v1)` and
  retries.
- **Routing at the relay:** traffic for a server goes to the tunnel that claimed it, else to the
  node's v1 tunnel. A new claim for a server replaces the older connection (a reconnect).
  Datagrams from a v2 tunnel count only for its claimed servers. A claim closes when its server
  leaves the node; every tunnel of a node closes when the node is removed or its fingerprint
  changes.
- **Authentication:** TLS 1.3 with mutual authentication and self-signed certificates (ECDSA P-256)
  pinned through the manager, so no public CA is involved. Each side generates its certificate on
  first start (`/data/agent/tunnel.key`, `/data/relay/tunnel.key`) and reports its SHA-256
  fingerprint to the manager. The agent gets the relay's fingerprint in its desired state and passes
  it to its relay-clients; the relay
  gets the fingerprints of its assigned nodes and accepts a client only if its certificate matches
  one of them, which also identifies the node. If a key is regenerated, the new fingerprint reaches
  the other side through the manager within a poll interval.
- **HTTP:** after the TLS handshake the relay writes a hello (magic `LHT`, version, a random 8-byte
  connection id, a random 32-byte UDP key), then yamux starts with the relay opening streams. Each
  stream starts with a header naming the server (`version kind len server_id`); the relay-client
  answers with one result byte (OK, unknown server, dial failed) and pipes the stream to
  `mtui-{shortid}:8080`.
- **UDP:** game datagrams use a separate UDP channel on the same port, so a lost packet never holds
  up the ones behind it. Layout: `type(1) conn_id(8) seq(8) [session(4) len(1) server_id payload]
  mac(16)`, with a truncated HMAC-SHA256 keyed with the connection's key. The type carries the
  direction, so datagrams cannot be reflected. The relay-client keeps the NAT mapping open with a
  keepalive every 15 s; a new MAC-valid source address replaces the old one only with a higher
  `seq`, so a replayed datagram cannot redirect traffic. The relay-client keeps one local socket per
  session and sends the payload to `engine-{shortid}:{port}`. Datagrams are authenticated but not encrypted, like the
  Luanti protocol itself.

## Updates

An admin sets the version every agent and every relay should run (Admin → Updates), and can override
it per node or relay, e.g. to try a release on one node first or to hold one back. A version is an
image tag or a `sha256:` digest. The manager never names a repository: an agent or relay always
updates within the repository it was installed from, so a compromised manager cannot make nodes run
an arbitrary image (it can still pick any tag of that repository). New install commands and compose
files start at the global version.

- **Asking:** agents and relays call their update endpoint every minute. It lives outside the
  versioned API and ignores the protocol header, so an agent too old for the manager's protocol still
  learns its update. Empty means updates are off.
- **Swapping:** a container cannot replace itself, so the agent (or the relay's updater) pulls the new
  image and starts a helper container from it, `{name}-updater`, which runs the new binary's
  `self-update` command with the launcher's mounts (docker socket, data dir) and no network. The
  helper renames the old container to `{name}-old` and stops it, creates `{name}` from the new image
  with the old container's settings (env, mounts, networks, restart policy, labels; minus what the
  old image itself brought and the hostname derived from the old id), starts it and waits for it to
  become healthy. Then it removes the old container. If the new one exits, restarts or is not healthy
  within 3 minutes, the helper removes it and starts the old one again.
- **Healthy** means the new process has had a heartbeat accepted by the manager: after its first one
  it writes a marker (`update-health.json`) with its start time, which the helper compares with the
  container's start. The updater updating itself only has to run stably for 10 s.
- **Results:** the helper records the outcome in the data dir (`update-result.json`); the launcher
  removes the finished helper. A failed version is retried after an hour; another version right
  away. The update state (`UPDATING`, `FAILED` with a message) goes to the manager in the heartbeat,
  together with the image the agent or relay runs, and the UI marks it pending, up to date or failed.
- **Robustness:** `Replace` is idempotent, and the helper has restart policy `on-failure:3`, so a
  helper killed half way picks up where it stopped (an existing `{name}-old` and a successor are
  recognized). The helper's flags are a contract between releases: an old version starts the new
  version's helper.
- **Relay-clients:** an agent update does not touch them: their spec hash follows
  `relayclient.Revision`, not the image, so the players stay connected. A relay-client is recreated
  (with the agent's current image, cutting off that server's players once) only when the Revision
  is bumped, which a release does whenever the relay-client's behaviour changes, or when its spec
  changes otherwise. Relay-client code changed without a bump reaches a server only when its
  relay-client is recreated for another reason.
- **Migration to relay-clients:** the first agent with relay-clients creates them on its first
  reconcile; the old agent's node-wide v1 tunnel ends with its container and the claims take over,
  so players reconnect once. Relay-clients need a v2 relay, one more reason relays go first.
- **Order:** the manager first, then relays, then agents (see [Protocols](#protocols)). Updates follow
  version *names*: a moving tag like `latest` is not pulled again while it stays the same name, so
  use fixed tags or digests.
- **Manager rollout:** every push to `master` publishes the images as `sha-<short>` (and `master`)
  and CI commits the manager's new tag to the deployment repo, which deploys it. Releases (`v*`
  tags) publish `X.Y.Z`, `X.Y` and `latest`; `latest` stays release-only, as new installs default to
  it. Agents and relays are never rolled out this way, only through Admin → Updates. Because the
  manager reaches production first and unannounced, CI fails a master push that raises
  `MinProtocolVersion` or `MinRelayProtocolVersion` (`scripts/protocol-guard.sh`), unless one of its
  commit messages contains `[protocol-break]`.

## Protocols

All calls are REST/HTTPS with JSON; DTOs live in `agentapi/`.

**Registration** (agent and relay alike): an admin creates the node (behind a relay) or relay; the
manager generates its id and a one-time registration token valid for 24 h, storing only the hash.
The agent or relay calls `register` with id and token and gets a random 32-byte secret, whose hash is
stored. From then on every call carries `Authorization: Bearer <id>:<secret>`. Rotating the token
invalidates the secret and yields a new install command. A relay secret is never accepted on agent
routes or the other way round.

**Versions:** agents and relays send their protocol version as a header. The manager accepts a range
(`agentapi.MinProtocolVersion` to `ProtocolVersion`, likewise for relays) and answers anything else
with 426. The manager is upgraded first; when a protocol version is raised, the minimum stays at the
previous one until no agent or relay speaks it any more, so they can be updated one by one. The
update endpoints are outside this check and must never change incompatibly:

| method | endpoint | auth | response |
|---|---|---|---|
| GET | `/api/agent/update` | agent bearer | `{version}` |
| GET | `/api/relay/update` | relay bearer | `{version}` |

The tunnel has versions of its own, negotiated through TLS ALPN (see [Tunnel](#tunnel)): a client
that offers none speaks 1, a relay-client offers `lht/2`. The relay serves both, which is why
relays are updated before agents. The hello and stream headers still carry
`tunnelproto.Version` 1.

**Agent** (`agentapi.ProtocolVersion`):

| method | endpoint | body | response |
|---|---|---|---|
| POST | `/api/agent/v1/register` | `{agent_id, registration_token, agent_version, docker_version}` | `{agent_secret}` |
| POST | `/api/agent/v1/heartbeat` | `{agent_version, agent_image?, update?, disk_free, containers[], tunnel_cert_fingerprint, tunnel?}` | `{desired_revision}` |
| GET | `/api/agent/v1/desired-state` | — | `{revision, relay?:{endpoint, cert_fingerprint}, servers:[{id, fqdn, port, engine_version, ui_version, jwt_key, mtui_mod_key, admin, state: PRESENT\|ABSENT, purge_data}]}` |
| POST | `/api/agent/v1/status` | `{revision_applied, servers:[{id, state, message, engine, ui}]}` | — |

`relay` is missing only until the relay has registered.

**Relay** (`agentapi.RelayProtocolVersion`):

| method | endpoint | body | response |
|---|---|---|---|
| GET | `/api/relay/v1/whoami` (no credentials) | — | `{ip}` |
| POST | `/api/relay/v1/register` | `{relay_id, registration_token, relay_version, public_ipv4, public_ipv6, tunnel_cert_fingerprint}` | `{relay_secret}` |
| POST | `/api/relay/v1/heartbeat` | `{relay_version, relay_image?, update?, public_ipv4, public_ipv6, tunnel_cert_fingerprint}` | `{desired_revision}` |
| GET | `/api/relay/v1/desired-state` | — | `{revision, tunnel_port, nodes:[{node_id, cert_fingerprint}], udp_routes:[{server_id, public_port, node_id}], http_routes:[{server_id, fqdn, node_id}]}` |
| POST | `/api/relay/v1/status` | `{revision_applied, nodes:[{node_id, connected, since, rx_bytes, tx_bytes}], routes:[{server_id, state, message}]}` | — |

**Public addresses:** `PUBLIC_IPV4`/`PUBLIC_IPV6` win when set. For a family left unset the relay
asks `/whoami` over that family only (forced `tcp4`/`tcp6`, no proxy), so a dual-stack relay learns
both addresses; it repeats this every 5 minutes, before registering and with the heartbeat, and
reports the result. `IP_DISCOVERY=false` turns this off. The manager answers with the address it
would record (`X-Forwarded-For` only with `TRUST_PROXY=true`); a relay that reports nothing, such as
one talking to an older manager, gets the heartbeat's source address recorded instead.

**Moving a node to another relay:** the manager allocates new ports on the new relay, bumps the
node's and both relays' revisions and points the servers' DNS at the new relay. The new relay opens
listeners and Traefik routers, the old one drops them, the agent points the relay-clients at the
new relay and recreates each engine on its new port. Players' saved addresses change. There is no direct access to
move back to.

**Ordering:** the agent reports its certificate in its first heartbeat, and the relay rejects the
node's relay-clients until its desired state has caught up (and a claim until the server's route
has arrived); both sides converge within one or two poll intervals. A relay
going OFFLINE changes no desired state: its servers show "relay offline" and nothing fails over.

## Configuration

| component | env vars |
|---|---|
| manager | `BASEURL`, `JWT_KEY`, `COOKIE_SECURE`, `WEBDEV`, `ADMIN_USERS`, `TRUST_PROXY`, `SERVER_CREATE_ADMIN_ONLY`, `DEFAULT_ENGINE_VERSION`, `DEFAULT_UI_VERSION`, `GITHUB_CLIENTID/SECRET`, `DISCORD_CLIENTID/SECRET`, `CDB_CLIENTID/SECRET`, `DNS_PROVIDER` (hetzner\|none), `HETZNER_DNS_TOKEN`, `HETZNER_ZONE_NAME`, `SERVER_DOMAIN_SUFFIX`, `AGENT_IMAGE`, `RELAY_IMAGE`, `ACME_EMAIL`, `PG*`, `LOGLEVEL` |
| agent | `MANAGER_URL`, `AGENT_ID`, `AGENT_TOKEN`, `DATA_DIR`, `AGENT_CONTAINER`, `RELAY_CLIENT_IMAGE`, `POLL_INTERVAL`, `ENGINE_IMAGE`, `UI_IMAGE`, `MTUI_FEATURES`, `PROVISION_GAME`, `SELF_UPDATE`, proxy vars, `LOGLEVEL` |
| relay-client | set by the agent: `CONFIG_DIR`, `TUNNEL_KEY`, `TUNNEL_CERT_FINGERPRINT` |
| relay | `MANAGER_URL`, `RELAY_ID`, `RELAY_TOKEN`, `DATA_DIR`, `PUBLIC_IPV4/6`, `IP_DISCOVERY`, `TUNNEL_PORT`, `HTTP_LISTEN`, `TRAEFIK_LISTEN`, `TRAEFIK_FILE`, `TRAEFIK_ENTRYPOINT`, `TRAEFIK_CERTRESOLVER`, `TRAEFIK_BACKEND_URL`, `POLL_INTERVAL`, `LOGLEVEL` |
| relay updater | `DATA_DIR`, `RELAY_CONTAINER`, `UPDATER_CONTAINER` (default: its hostname), `LOGLEVEL` |

Traefik is configured by flags in the generated compose file.

## Trade-offs

- **The relay is a single point of failure** for the servers behind it; there is no failover.
- **Player IPs are lost:** the engine sees every player coming from its relay-client, so Luanti IP bans and
  per-IP limits do not work. mtui still gets the real IP from `X-Forwarded-For`.
- **TLS ends twice:** Traefik decrypts mtui traffic and the relay re-encrypts it into the tunnel, so
  the relay host sees mtui traffic in clear text and must be trusted like the manager.
- **All traffic takes the detour through the relay**, which costs latency, and the relay's CPU and
  bandwidth limit how many players it can carry. Even a single-host setup needs a relay (it can run on
  the node itself, see `docker-compose.yml`).
- **No mtui without a domain suffix.**
- **Some updates interrupt play:** an agent update does not, but a relay update interrupts every
  server behind it, and a relay-client recreated for a new Revision disconnects that server's
  players. There is no maintenance window yet.
- **Three containers per server:** each relay-client keeps its own TLS connection and keepalive to
  the relay, which grows linearly with the servers. All of a node's relay-clients hold the node's
  private tunnel key (read-only); it is mounted into nothing else.
- **The agent sees relay-clients only through files:** a `status.json` older than 45 s counts as
  disconnected.
- **Swapped containers drift from their compose file:** an updated relay container runs a newer
  image than the compose file names; `docker compose up` would recreate it with the old one.

## Testing

- `docker compose run --rm integration-test`: unit and DB tests against postgres (DB tests skip
  unless `PGHOST` is set). They cover repos, port allocation, tokens, desired-state assembly, the
  reconcile planner with a fake docker client, Traefik config, `tunnelproto` framing and MACs, and
  API contracts (the real manager router against the real agent and relay clients, and a node
  whose relay-client's tunnel comes up through a real relay).
- In-process tunnel tests: a real relay and tunnel client against UDP echo and HTTP servers,
  including WebSockets, reconnects, rejected certificates, forged datagrams and key rotation; v2
  claims next to and instead of a v1 tunnel, rejected claims, a relay too old for v2; the
  relay-client following `desired.json` and reporting in `status.json`.
- `go test -tags e2e ./agent/reconcile/`: the reconciler against the real docker daemon and images
  (see `e2e_test.go` for how to run it).
- `go test -tags e2e ./selfupdate/`: container swaps against the real docker daemon: success,
  rollback, host networking, and the full flow through a helper built from the relay binary.
- `scripts/e2e-relay.sh up|down`: end to end in its own compose project: relay, Traefik, a node and a
  server; checks a Luanti client handshake through `localhost:{port}`, mtui through Traefik, that the
  relay-client runs, and that a game session survives `docker restart` of the agent. The agent
  runs from source there, so the script builds an agent image for the relay-clients.

## Not yet built

- **Postgres storage per server:** an optional `db-{shortid}` Postgres container per server on an
  internal per-server network, with the engine started only once it is healthy and the backend keys
  merged into `world.mt`. SQLite stays the default.
- **Jobs and backups:** jobs carried in the desired state, `pg_dump` snapshots uploaded to S3 through
  presigned URLs from the manager (nodes hold no S3 credentials), retention and restore.
- **SQLite export and import:** built on the engine's `--migrate*` flags, so the hosting never
  depends on Luanti's database schemas.

Out of scope so far: billing, custom domains, metrics, mail.
