# Architecture: luanti-hosting (manager + agent + relay)

![Architecture overview](luanti-hosting-architecture.svg)

*The diagram predates relay-only access (§11): it still shows a direct node ("Node A") and relays as optional.*

## Context
A new project, separate from mt-hosting-manager. Today the manager provisions Hetzner VMs itself and pushes files over SSH. The new design turns that around. Admins bring their own docker hosts ("nodes") and run an **agent** on each one. The agent registers with the **manager** and then pulls the desired state over REST/HTTPS. Users create Luanti servers in the manager's web UI, and the agents deploy them: the agent runs the Luanti engine itself, and mtui runs next to it only as a view and admin tool. **Every node is behind a relay**: a host with a public IP that accepts the game's UDP traffic and the mtui HTTP traffic and forwards both itself, over a TLS-encrypted tunnel connection that the node's agent opens to the relay. Players never connect to a node, and nodes publish no ports, so they can sit behind NAT, carrier-grade NAT or a closed firewall. A Traefik instance next to the relay terminates TLS for mtui.

Only admins register, configure and remove nodes and relays. Normal users can only create and manage their own servers on the nodes the admins provide.

The MVP is done when three things work:
1. Login works (local, GitHub, Discord, ContentDB).
2. An admin can register and set up a node.
3. A user can create a server and reach it.

Decisions made:
- **Agent install:** the admin copies a `docker run` command shown by the manager. The manager holds no SSH keys.
- **Login:** local login plus GitHub, Discord and ContentDB OAuth.
- **Roles:** ADMIN registers and manages nodes and relays, and sees all servers and users. USER creates, changes and deletes only their own servers and picks one of the admin-provided nodes (or auto). Users cannot own nodes or relays.
- **Server stack:** the agent provisions and runs the Luanti engine container itself (image, config, restarts). Which game a server runs is chosen and installed in mtui, not in the manager. mtui is only a view and admin tool next to it and never starts, stops or upgrades the engine. The agent runs no reverse proxy and does no TLS/ACME, and it publishes no ports: mtui is served over HTTPS by the relay's Traefik, the game through the relay's UDP ports.
- **Database:** PostgreSQL.
- **Relays:** required. A relay is a separate component (`luanti-hosting-relay`) that only admins register in the manager, the same way as nodes. Every node is created behind one and can only move to another, never to direct access (§11). Relays were built after the MVP (§8).

Proposed location: a new monorepo at `/home/thomas/secure/luanti-hosting` (path can be changed). It builds three binaries and three images (manager, agent, relay) that share one API-types package, so the REST contract cannot drift between them.

---

## 1. Repository layout
```
luanti-hosting/
  go.mod                       module github.com/<org>/luanti-hosting
  cmd/manager/main.go
  cmd/agent/main.go
  cmd/relay/main.go
  agentapi/                    shared REST DTOs + version constant (manager <-> agent and manager <-> relay contracts)
  manager/
    types/                     entities (gorm tags), config.go, claims.go
    db/                        repos, migrate.go, migrations/NN_*.up.sql (embedded)
    core/                      business logic: users, nodes, servers, port alloc, tokens, dns
    dns/                       Provider interface + hetzner impl + "none" impl
    web/                       handlers, middleware, oauth, agent API
    public/                    Vue3 plain-JS SPA (same style as mt-hosting-manager), embed.go
  agent/
    client/                    HTTP client for manager (bearer auth, retries)
    reconcile/                 desired-state -> docker reconciliation loop
    docker/                    thin wrapper over docker SDK (containers, networks, images)
    templates/                 minetest.conf defaults (embed.FS)
    tunnel/                    tunnel client: dials the relay, serves HTTP streams and UDP sessions (the only way in)
  relay/
    client/                    HTTP client for manager (shares the bearer/retry code with agent/client)
    tunnel/                    tunnel server: accepts agent connections (mutual TLS), authenticates them
    udp/                       public UDP listeners and per-player sessions
    httpproxy/                 plain HTTP listener behind Traefik, routes by Host to the agent's tunnel
    traefik/                   Traefik HTTP-provider endpoint (dynamic config generated from desired state)
  tunnelproto/                 shared framing for the agent <-> relay tunnel (stream headers, UDP datagram header + MAC), self-signed cert generation and fingerprint pinning
  Dockerfile.manager  Dockerfile.agent  Dockerfile.relay
  docker-compose.yml           dev: postgres, manager, a local agent (DinD or host socket)
  .github/workflows/build.yml
```
Patterns carried over from mt-hosting-manager:
- gorilla/mux, gorm (pgx), golang-migrate with iofs
- golang-jwt cookie sessions, `luanti-golang/oauth`, logrus
- statigz embed, and `WEBDEV=true` to serve files live from disk
- the `SetupRepos(t)` test pattern, which skips unless `PGHOST` is set
- new dependency for the tunnel: `github.com/hashicorp/yamux` (stream multiplexing over one TCP connection)
- reference files in the old repo: `web/api.go`, `web/oauth_callback.go`, `core/register.go`, `types/claims.go`, `db/util.go` (`FindSingle[T]`), `public/embed.go`

## 2. Components

### luanti-hosting-manager
- **Web UI and user API** (`/api/...`, cookie JWT): login and register, plus CRUD on the user's own servers and their status. For the create form, users get only a read-only list of selectable nodes (`GET /api/nodes`: id, name, alias, online, free capacity). They cannot manage nodes or relays and see no relay details.
- **Admin API** (`/api/admin/...`, role ADMIN only; every node and relay write goes through here): user list, node CRUD, relay CRUD, assigning a node to a relay, issuing agent and relay tokens, the install commands, node and relay health, and a list of all servers.
- **Agent API** (`/api/agent/v1/...`, bearer token): register, heartbeat, desired state and status reports. See §4.
- **Relay API** (`/api/relay/v1/...`, bearer token): the same four calls for relays. See §4a.
- **DNS:** a `dns.Provider` interface (`List`, `Ensure`, `Delete` of single-value records) with a Hetzner implementation on the Cloud API's zones (hcloud-go), ported from `worker/dns.go`. Records it creates carry the label `managed-by=luanti-hosting`, and `List` returns only those, so records made by hand are never touched. Each relay gets A/AAAA `{relay}.relay{SERVER_DOMAIN_SUFFIX}`, each server a CNAME `{dns_name}{SERVER_DOMAIN_SUFFIX}` to its relay. Nodes get no records: nobody connects to them. A `none` provider lets admins point a wildcard record at the relay by hand. Without `SERVER_DOMAIN_SUFFIX` the manager manages no records, shows the relay's IP as the server's game address, and mtui is unreachable (Traefik routes by name and needs one for its certificate).
- **Background loop:** this replaces the job worker. One goroutine:
  - marks nodes and relays OFFLINE when there is no heartbeat for 60s
  - reconciles DNS records for relays and servers every 5 minutes and right after a change (diff of desired against listed records, so records of servers removed while the manager was down are cleaned up too). A server resolves to its relay's IPs.
  - servers being removed are deleted as soon as the agent's status report says REMOVED, so there is nothing to garbage-collect

  Long work happens on the agent, so the manager needs no step machine.

### luanti-hosting-agent
- Runs in a docker container with these mounts:
  - `/var/run/docker.sock`
  - `/data:/data` (same path inside and out)
- Env vars: `MANAGER_URL`, `AGENT_ID`, `AGENT_TOKEN`, `DATA_DIR=/data`, plus optional `AGENT_CONTAINER` (the agent's own container, default its hostname, which docker sets to the container id).
- Uses the docker SDK (`github.com/moby/moby/client`, the successor of `github.com/docker/docker/client`), not the compose CLI, so there is no extra binary and it gets structured errors.
- On first start it calls **register**, then runs two loops:
  - a heartbeat every 15s that reports versions, free disk, the containers it manages and its tunnel certificate's fingerprint. The manager records the address the calls come from, for information only.
  - a reconcile loop that polls desired state every 10s, or immediately when the revision changes (the heartbeat response carries `desired_revision`)
- **Node bootstrap** (part of reconcile, idempotent):
  - creates the docker network `luanti`, IPv6-enabled where possible
  - attaches the agent's own container to it, so the tunnel reaches every engine and mtui by container name. An agent that does not run in a container cannot, and reconcile fails with that message.
- **Per server `{id}`** (labels `luanti-hosting.server-id={id}`, `luanti-hosting.managed=true`):
  - **files:**
    - `/data/servers/{id}/world/`, owned by the engine image's user (uid 30000), with a templated `minetest.conf` (server name, admin, `server_address = {fqdn}` so announcements name the relay, and the settings that connect the engine to mtui) and a `world.mt` (sqlite backends, `gameid = game`), each written only if it does not exist yet. The port is not in the file: the command line sets it.
    - the game lives **inside the world**: mtui installs a game into `world/game` and mods into `world/worldmods`, and the engine loads `world/game` as the world's embedded game. There is no separate games dir.
  - **engine container `engine-{shortid}`**, created and owned by the agent:
    - image `ghcr.io/luanti-org/luanti:{engine_version}`
    - runs the dedicated server with `--world /world --config /world/minetest.conf --port {port} --logfile /world/debug.txt` (mtui tails that log). `{port}` is the server's public port on the relay; the engine listens on it inside its own network namespace, so two servers on one node never collide, and the port it announces is the one players use.
    - publishes nothing on the host
    - **started only once a game is installed:** the agent creates the engine container only when `world/game/game.conf` exists (and removes it again if the game disappears). Until then the server is in state `SETUP` with the message "install a game in mtui", so the engine doesn't crash-loop on a fresh server.
    - on the `luanti` network, restart policy `unless-stopped`, labelled `luanti-hosting.role=engine`
    - mounts only the server's world dir at `/world`, not the docker socket
    - each container carries a hash of its spec (label `luanti-hosting.spec`). A changed spec, e.g. a new `engine_version`, makes the agent pull the new image first and then recreate the container, so a version that cannot be pulled leaves the old one running. The world stays on disk. A container stopped by hand is started again.
  - **mtui container `mtui-{shortid}`**, the view and admin tool:
    - image `ghcr.io/luanti-golang/mtui:{ui_version}`
    - env `WORLD_DIR=/world`, `MINETEST_CONFIG`, `TAIL_ENGINE_LOGFILE`, `JWT_KEY`, `API_KEY` (= the server's `mtui_mod_key`), `SERVER_NAME`, `INSTALL_MTUI_MOD=true`, `ENABLE_FEATURES` (agent env `MTUI_FEATURES`, default `api,shell,luashell,minetest_config,modmanagement,signup,chat,minetest_web`), `PROVISION_GAME` (agent env `PROVISION_GAME`, default `https://github.com/luanti-org/minetest_game`: the game mtui installs into `world/game` on first start), `COOKIE_SECURE=true` (it is only ever served over HTTPS, through the relay). mtui has no engine control at all, and it gets **no docker socket**. Hostname `mtui-{shortid}`. It runs as `30000:30000`, the engine image's user and owner of the world dir, so files mtui writes (the game, mods, config) stay writable for the engine.
    - mounts the world dir (which holds the game) so it can show and edit files, mods and config
    - on the `luanti` network, labelled `luanti-hosting.role=ui`; publishes nothing. The agent's tunnel reaches it at `mtui-{shortid}:8080`, and players' browsers at `https://{fqdn}/` through the relay.
    - talks to the running engine only through mtui's companion mod (chat, players, console, stats). The mod reaches mtui at `http://mtui-{shortid}:8080` over the `luanti` network; the agent writes that URL, a shared key and `secure.http_mods` into `minetest.conf`. With `INSTALL_MTUI_MOD=true` mtui clones its mod into `worldmods/mtui` itself, and writes the same URL (from its hostname) and key when the `minetest_config` feature is on.
  - **restarting the engine from mtui:** mtui asks the engine to shut down through the mod, and docker's restart policy brings it back up. Starting, stopping, upgrading and recreating the engine otherwise happen only through the manager and agent.
  - since the agent starts every container itself, host paths no longer have to equal container paths. `/data` is still mounted at the same path in the agent for simplicity.
- **Removal:** stop and remove the labelled containers (engine and mtui); the shared `luanti` network stays. With `purge_data=true` the world dir is deleted too. Without it the dir is moved to `/data/trash/{id}-{ts}`.
- **Status:** the agent reports each server as `SETUP` (no game installed yet), `RUNNING`, `STARTING`, `ERROR(msg)` or `REMOVED`, derived mainly from the engine container (state, exit code, restart count). The mtui container's state is reported separately, so a broken mtui doesn't mark the game server as down.
- **Relay tunnel** (the only way in; the desired state's `relay` block, see §4a, is missing only until the relay has registered):
  - no extra privileges and no host networking: the agent only opens outbound connections, which works behind NAT
  - on its first start the agent generates a self-signed tunnel certificate (ECDSA P-256), keeps key and certificate in `/data/agent/tunnel.key`, and reports only the certificate's SHA-256 fingerprint in every heartbeat. The manager passes the fingerprint on to the relay.
  - it dials the relay's tunnel endpoint (`TCP` and `UDP` on the same port, e.g. 7400) over **TLS 1.3 with mutual authentication**: it presents its own certificate and accepts the relay only if the relay's certificate matches the fingerprint from the desired state. It keeps the connection open and reconnects with backoff.
  - **HTTP:** the relay opens a yamux stream per upstream connection, with a header naming the server (`version(1) kind(1) len(1) server_id`). The agent looks the server up in its own desired state, answers with one result byte (OK, unknown server, dial failed) and then pipes the stream to `mtui-{shortid}:8080` on the `luanti` network without looking at the HTTP inside.
  - **UDP:** datagrams arrive on the agent's UDP channel with a `{server, session}` header. The agent keeps one local UDP socket per session, sends the payload to `engine-{shortid}:{port}` (the engine, on the `luanti` network), and sends replies back with the same header. Sessions expire after 120s without traffic.
  - moving the node to another relay reconnects the tunnel there

### luanti-hosting-relay
- A Go application on a host with a public IPv4 (and ideally IPv6) address, deployed as a docker compose stack together with a **Traefik** container. It is exposed on the internet and forwards both kinds of traffic itself, in userspace:
  - **Luanti game traffic (UDP):** the relay listens on public `UDP {port}` for each server and forwards the datagrams through the tunnel to the agent
  - **mtui (HTTP):** Traefik terminates TLS for `https://{fqdn}/` and passes the request in plain HTTP to the relay, which routes it by `Host` through the tunnel to the agent
- **Publicly exposed ports:**
  - `UDP {port_range}` (e.g. 30000–30999): the relay, game traffic
  - `TCP+UDP 7400`: the relay's tunnel endpoint, where agents connect
  - `TCP 80/443`: Traefik
  - the relay's internal HTTP listener (`127.0.0.1:7480`) and Traefik provider endpoint (`127.0.0.1:7481`) are not exposed
- Both containers use `network_mode: host`. Publishing a range of a thousand UDP ports through docker's port mapping is slow and fragile, and Traefik reaches the relay on localhost.
- Env vars: `MANAGER_URL`, `RELAY_ID`, `RELAY_TOKEN`, `DATA_DIR`, plus optional `PUBLIC_IPV4`, `PUBLIC_IPV6` overrides and `TUNNEL_PORT`.
- Same lifecycle as the agent: **register** on first start, save the secret to `/data/relay/credentials.json`, then a heartbeat loop and a reconcile loop that polls desired state (§4a).
- **Tunnel TLS:**
  - the tunnel's TCP connection is **TLS 1.3 with mutual authentication**, using self-signed certificates pinned through the manager. This needs no public CA and no coupling to Traefik's certificates.
  - the relay generates its tunnel certificate on first start (key and certificate in one PEM file, `/data/relay/tunnel.key`) and reports the SHA-256 fingerprint at registration and in every heartbeat. Agents get it in their desired state.
  - the agent's certificate fingerprint arrives at the relay through its desired state. The relay accepts a TLS client only if its certificate fingerprint belongs to a node assigned to this relay, and so knows which node is connecting. No separate tunnel secret is needed.
  - **key loss or rotation:** if either side's key is regenerated (e.g. lost `/data`), the new fingerprint reaches the manager over the side's authenticated heartbeat, and the manager updates the other side's desired state. The tunnel reconnects after one poll interval.
- **Tunnel server:** accepts agent connections on `TCP 7400` (TLS as above). HTTP requests travel as yamux streams inside this TLS connection. Game datagrams use a separate UDP channel on `UDP 7400`, so a lost packet never holds up the ones behind it, which a TCP tunnel would do.
- **UDP channel:**
  - when the TLS connection is set up, the relay sends a random 32-byte key for this connection over it.
  - the key travels in a **hello** the relay writes right after the TLS handshake (magic `LHT`, version, a random 8-byte connection id, the 32-byte key); then yamux starts on the connection, with the relay as the side that opens streams.
  - each datagram carries a truncated HMAC-SHA256 (16 bytes) keyed with it. The relay drops datagrams with a bad MAC, so nobody can inject or redirect game traffic by spoofing the agent's address.
  - datagram layout (`tunnelproto`): `type(1) conn_id(8) seq(8) [session(4) len(1) server_id payload] mac(16)`. The type carries the direction (agent data/keepalive, relay data/keepalive-ack), so a datagram cannot be reflected; the connection id picks the key; `seq` counts up per sender.
  - the agent registers its UDP source address with its first authenticated datagram and keeps the NAT mapping open with a keepalive every 15s, which the relay acknowledges. A new MAC-valid source address (the NAT mapping changed) replaces the old one only if its `seq` is higher than any seen before, so a recorded datagram replayed from elsewhere cannot redirect traffic.
  - the datagrams themselves are **not encrypted**. The Luanti protocol is unencrypted on a direct connection as well, so this leaves game traffic no more exposed than without a relay. DTLS could be added later if that changes.
- **UDP forwarding:** per public port, the relay keeps a session for each player address (`ip:port`) with a session id. Datagrams from the player go to the agent as `{server, session, payload}`, and replies from the agent go back to that player from the same public port. Sessions expire after 120s without traffic.
- **HTTP forwarding:** a Go `httputil.ReverseProxy` on `127.0.0.1:7480` whose transport opens a yamux stream to the right agent instead of a TCP connection. It keeps Traefik's `X-Forwarded-For`/`X-Forwarded-Proto` headers and supports WebSocket upgrades (mtui uses them). An unknown `Host` or a disconnected node returns 502.
- **Instructing Traefik:** the relay serves Traefik's dynamic configuration on `127.0.0.1:7481` (Traefik's HTTP provider polls it every 5s). It generates one router per server: rule `Host({fqdn})`, entrypoint `websecure`, the ACME cert resolver, and the relay's HTTP listener as the only service. Traefik's static config (entrypoints, HTTP-to-HTTPS redirect, ACME with the HTTP challenge, the HTTP provider) is part of the compose file the manager generates. Traefik obtains and renews the certificates.
- **Known consequences of this design** (accepted for v1):
  - **Player IPs are lost:** the engine sees every player coming from the agent's address on the `luanti` network. Luanti IP bans and per-IP limits don't work on any server. mtui still gets the real IP from `X-Forwarded-For`. A follow-up could have the relay record session → player IP and enforce bans itself.
  - **The relay is a single point of failure** for all servers behind it; nothing fails over automatically.
  - **TLS ends twice:** Traefik decrypts mtui traffic and passes it to the relay in plain HTTP on localhost, and the relay sends it on through the TLS tunnel. The relay host can see mtui traffic in clear text, so it has to be trusted like the manager.
  - all relayed traffic passes through the relay process, so its CPU and bandwidth limit how many players a relay can carry
- **IPv6:** the relay can accept players and agents over IPv6 without anything extra, since forwarding happens in userspace. The manager publishes AAAA records for servers when their relay has `public_ipv6`.
- **Status:** per node, whether the tunnel is connected, since when, and the bytes transferred; per route, OK or `ERROR(msg)`, e.g. a port that is already taken on the relay host.
- Reconcile is idempotent and declarative like the agent's: the relay opens and closes UDP listeners and updates the Traefik config and the accepted agent certificate fingerprints from the desired state. If the manager is unreachable, it keeps working on the last state it received.

## 3. Data model (PostgreSQL; uuid varchar(36) ids, unix bigint timestamps)
| table | key columns |
|---|---|
| `user` | id, name (unique), hash, type (LOCAL/GITHUB/DISCORD/CDB), external_id, role (USER/ADMIN), mail, created, lastlogin |
| `node` | id, name (DNS label), alias, state (CREATED/ONLINE/OFFLINE/DISABLED), token_hash, registration_token_hash, registration_expires, ipv4, ipv6 (where the agent's calls come from, informational), agent_version, docker_version, last_seen, max_servers, desired_revision, revision_applied, relay_id (not null), tunnel_cert_fingerprint, tunnel_connected, tunnel_since, tunnel_rx_bytes, tunnel_tx_bytes |
| `relay` | id, name (DNS label), alias, state (CREATED/ONLINE/OFFLINE/DISABLED), token_hash, registration_token_hash, registration_expires, public_ipv4, public_ipv6, relay_version, last_seen, tunnel_port, tunnel_cert_fingerprint, port_range_start, port_range_end, desired_revision, revision_applied |
| `server` | id, user_id, node_id, relay_id (not null), name, dns_name (unique), port (public UDP port on the relay), engine_version, ui_version, jwt_key, mtui_mod_key, admin, state (CREATED/PROVISIONING/SETUP/RUNNING/ERROR/REMOVING/REMOVED), status_message, purge_data, engine_state, engine_restarts, engine_image, ui_state, ui_image, relay_state, relay_message, status_updated, created |
| `audit_log` | id, user_id, node_id, server_id, type, message, timestamp |

- Every user-visible change to a node's servers runs in one transaction that also increments `node.desired_revision`.
- **Ports:** allocated automatically on create, as the lowest free port in the range of the node's relay (e.g. 30000–30999), enforced with a unique `(relay_id, port)` constraint. Several nodes share one relay, so the port is unique across all of them. `server.relay_id` is a copy of the node's relay, set when the server is created or the node moves, so that constraint can live on one table. The engine listens on the same port inside its container; mtui always listens on 8080 inside its own.
- **Node placement:** the user picks one of the admin-registered nodes (ONLINE or OFFLINE), or the manager picks the ONLINE node with the fewest servers that is still under `max_servers`. Either way the node's relay must have registered (its address and certificate are known) and not be disabled, and have a free port; otherwise nobody could reach the server. `max_servers = 0` drains a node: it keeps its servers but gets no new ones. Capacity and port are checked under row locks on the node, then the relay.
- **Removal:** a server goes to REMOVING (ABSENT in the desired state) and keeps its port until the agent reports REMOVED. An admin can *forget* a server whose node is gone for good: the row is deleted right away and anything still on the node stays there.
- **Revisions:** a change that affects a relay (a node created, moved, disabled or removed, a server created or deleted, a new tunnel certificate fingerprint from the node or the relay) increments both `node.desired_revision` and `relay.desired_revision` in the same transaction.
- **Public address of a server:** `{fqdn}:{port}` for the game and `https://{fqdn}/` for mtui, both on the relay. Without a domain suffix the game address uses the relay's IP and there is no mtui URL. The manager computes this in one place (`core`) and the UI only displays it.

## 4. Manager ↔ agent protocol (REST/HTTPS, JSON; DTOs in `agentapi/`)

**Registration**
1. An admin creates a node behind a relay (`POST /api/admin/nodes` with `relay_id`, role ADMIN), which sets state=CREATED. A missing, unknown or disabled relay is refused. The manager generates `agent_id` (the node id) and a one-time `registration_token` that expires after 24h. Only its hash is stored. The UI then shows:
   ```
   docker run -d --name luanti-agent --restart unless-stopped \
     -v /var/run/docker.sock:/var/run/docker.sock -v /data:/data \
     -e MANAGER_URL=https://hosting.example -e AGENT_ID=<id> -e AGENT_TOKEN=<reg-token> \
     ghcr.io/<org>/luanti-hosting-agent:<version>
   ```
2. The agent calls `POST /api/agent/v1/register` with `{agent_id, registration_token, agent_version, docker_version}`.
3. The manager answers with `{agent_secret}`, a random 32-byte value whose hash is stored in `token_hash`. The node becomes ONLINE.
4. The agent saves the secret to `/data/agent/credentials.json`, so it survives restarts. If that file exists, the agent skips registration.
5. An admin can rotate the token. Doing so invalidates the secret and gives a new install command.

**Steady state.** Every call carries the header `Authorization: Bearer <agent_id>:<secret>`.

| method | endpoint | body | response |
|---|---|---|---|
| POST | `/api/agent/v1/heartbeat` | `{agent_version, disk_free, containers[], tunnel_cert_fingerprint, tunnel?:{connected, since}}` | `{desired_revision}` |
| GET | `/api/agent/v1/desired-state` | — | `{revision, relay?:{endpoint (host:tunnel_port), cert_fingerprint}, servers:[{id, fqdn, port (public, on the relay), engine_version, ui_version, jwt_key, mtui_mod_key, admin, state: PRESENT\|ABSENT, purge_data}]}` (`relay` is missing only until the relay has registered) |
| POST | `/api/agent/v1/status` | `{revision_applied, servers:[{id, state, message, engine:{state, restarts, image}, ui:{state, image}}]}` | — |

- Version check: `agentapi.ProtocolVersion` (2 since relay-only access) is sent as a header. The manager rejects incompatible agents with 426, and the UI shows that the node is outdated.
- Desired state is declarative, so the agent can be restarted at any time and simply converges again. Deleting a server sets it to ABSENT until the agent reports REMOVED; then the manager deletes the row.

## 4a. Manager ↔ relay protocol (REST/HTTPS, JSON; DTOs in `agentapi/`)
- **Registration** works like the agent's: an admin creates a relay in the manager (`POST /api/admin/relays`, role ADMIN) (name, public port range, tunnel port, ACME email) and gets a one-time `docker-compose.yml` with the relay and Traefik:
   ```yaml
   services:
     relay:
       image: ghcr.io/<org>/luanti-hosting-relay:<version>
       network_mode: host
       restart: unless-stopped
       volumes: ["/data/relay:/data/relay"]
       environment:
         MANAGER_URL: https://hosting.example
         RELAY_ID: <id>
         RELAY_TOKEN: <reg-token>
     traefik:
       image: traefik:v3
       network_mode: host
       restart: unless-stopped
       volumes: ["/data/relay/acme:/acme"]
       command:
         - --entrypoints.web.address=:80
         - --entrypoints.web.http.redirections.entrypoint.to=websecure
         - --entrypoints.websecure.address=:443
         - --certificatesresolvers.le.acme.email=<ACME_EMAIL>
         - --certificatesresolvers.le.acme.storage=/acme/acme.json
         - --certificatesresolvers.le.acme.httpchallenge.entrypoint=web
         - --providers.http.endpoint=http://127.0.0.1:7481/traefik/config
         - --providers.http.pollinterval=5s
   ```
  `POST /api/relay/v1/register` sends `{relay_id, registration_token, relay_version, public_ipv4, public_ipv6, tunnel_cert_fingerprint}` and gets `{relay_secret}` back. The relay becomes ONLINE and the manager creates its DNS records (`{name}.relay{SERVER_DOMAIN_SUFFIX}`).
- **Steady state:** `Authorization: Bearer <relay_id>:<secret>`. The manager keeps agent and relay credentials in separate tables, and a relay secret is never accepted on agent routes or the other way round.

| method | endpoint | body | response |
|---|---|---|---|
| POST | `/api/relay/v1/heartbeat` | `{relay_version, public_ipv4, public_ipv6, tunnel_cert_fingerprint}` | `{desired_revision}` |
| GET | `/api/relay/v1/desired-state` | — | `{revision, tunnel_port, nodes:[{node_id, cert_fingerprint}], udp_routes:[{server_id, public_port, node_id}], http_routes:[{server_id, fqdn, node_id}]}` (the agent knows where each server's engine and mtui are; http routes need a domain suffix) |
| POST | `/api/relay/v1/status` | `{revision_applied, nodes:[{node_id, connected, since, rx_bytes, tx_bytes}], routes:[{server_id, state, message}]}` | — |

- **Moving a node to another relay** (admin, node detail page): the manager allocates ports on the new relay for the node's servers, bumps the node's and both relays' revisions, and points the servers' DNS at the new relay. The new relay opens the UDP listeners and adds the Traefik routers on its next reconcile, the old one drops them, and the agent dials the new relay and recreates each engine on its new port. Player addresses change (new port, new IP), so the UI warns that connected players will drop and saved server addresses stop working. There is no way back to direct access.
- **Ordering:** the agent creates its tunnel certificate on its first start and reports it in its first heartbeat, but the relay's desired state may still lack the fingerprint for a poll interval and it rejects the TLS handshake until then. A relay that has not registered yet is not in the agent's desired state, and its nodes get no servers. Both sides converge within one or two poll intervals.
- A relay that goes OFFLINE does not change the desired state. Its servers show "relay offline" in the UI, and nothing fails over automatically in v1.

## 5. Authentication (manager UI)
- JWT claims are `{user_id, name, role}`, signed HS256 with `JWT_KEY` and stored in an HttpOnly, SameSite=Lax cookie. Lax is needed for the OAuth redirect flow. The session refreshes on `GET /api/login`.
- Local login uses bcrypt, and registration is protected by a captcha (dchest/captcha).
- GitHub, Discord and ContentDB OAuth use `luanti-golang/oauth`. Each provider is enabled only when its env vars are set. The callback `/oauth_callback/{provider}` finds the user or auto-registers them, with name-clash suffixing (port of `core/register.go`).
- Bootstrapping the first admin: the env var `ADMIN_USERS=name1,name2` promotes matching users at login.
- Agent and relay auth are completely separate (§4, §4a), and those routes never accept cookies.
- Admin routes check the role against the database on every request, not only the JWT claim, so a demoted admin loses access right away.

## 6. Configuration (env)
- **Manager:**
  - core: `BASEURL`, `JWT_KEY`, `COOKIE_SECURE`, `WEBDEV`, `ADMIN_USERS`, `TRUST_PROXY`
  - servers: `DEFAULT_ENGINE_VERSION`, `DEFAULT_UI_VERSION` (preselected image tags, default `latest`)
  - OAuth: `GITHUB_CLIENTID/SECRET`, `DISCORD_CLIENTID/SECRET`, `CDB_CLIENTID/SECRET`
  - DNS: `DNS_PROVIDER` (hetzner|none), `HETZNER_DNS_TOKEN`, `HETZNER_ZONE_NAME`, `SERVER_DOMAIN_SUFFIX` (e.g. `.luanti.example`)
  - `AGENT_IMAGE`, `RELAY_IMAGE`, `ACME_EMAIL` (default for the generated relay compose file), the standard `PG*` vars, `LOGLEVEL`
- **Agent:** `MANAGER_URL`, `AGENT_ID`, `AGENT_TOKEN`, `DATA_DIR`, `AGENT_CONTAINER`, `POLL_INTERVAL`, `LOGLEVEL`, `ENGINE_IMAGE` / `UI_IMAGE` (repositories, default `ghcr.io/luanti-org/luanti` / `ghcr.io/luanti-golang/mtui`), `MTUI_FEATURES`, `PROVISION_GAME`, and the proxy vars `http_proxy` / `https_proxy` / `no_proxy` (lower and upper case), which the agent passes on to the engine and mtui containers; the engine also gets `mtui-{shortid}` appended to `no_proxy` so its mod reaches mtui directly
- **Relay:** `MANAGER_URL`, `RELAY_ID`, `RELAY_TOKEN`, `DATA_DIR`, `PUBLIC_IPV4/6`, `TUNNEL_PORT`, `POLL_INTERVAL`, `LOGLEVEL`. Traefik is configured by flags in the generated compose file (§4a).

## 7. Frontend pages (MVP)
- Login and register, with the OAuth buttons.
- **User:**
  - *My servers*: a list with state badges
  - *Create server*: name, node (or auto), engine version, mtui version
  - no node or relay pages: the only node UI for users is the node picker in *Create server*
  - *Server detail*: the public game address and mtui link (on the relay, see §3), status message, engine status and restart count, change engine or mtui version, restart engine, delete
- **Admin:**
  - *Nodes*: a list showing online/offline, last seen and versions
  - *Create node*: name, alias, max servers and the relay (required); then shows the install command and a copy button
  - *Node detail*: servers, rotate token, disable, move to another relay, tunnel status (connected/disconnected)
  - *Relays*: a list showing online/offline, last seen, version, public IPs, number of nodes and routes
  - *Create relay*: name, public port range, tunnel port, ACME email; then shows the compose file and a copy button
  - *Relay detail*: assigned nodes with tunnel status and traffic, routes, rotate token, disable
  - *All servers*

## 8. Implementation order (MVP)
1. [x] **Scaffold:** the monorepo, both mains, `agentapi`, the Dockerfiles, a dev compose with postgres, and CI.
2. [x] **Manager core:** migrations for user/node/server/audit_log, the repos, config, and the `SetupRepos` test helper.
3. [x] **Login:** local, then OAuth (×3), JWT middleware, role check, SPA shell with login pages. → *MVP goal 1*
4. [x] **Nodes:** admin CRUD, registration tokens, agent register and heartbeat endpoints, offline detection, admin UI with the install command.
5. [x] **Agent v1:** register, persist credentials, heartbeat, and node bootstrap (the `luanti` network). → *MVP goal 2*
6. [x] **Servers:** user CRUD, port allocation, desired-state and status endpoints, DNS provider (hetzner and none).
7. [x] **Agent reconcile:** create and remove the engine and mtui containers, the world and games dirs and minetest.conf (including the mtui mod settings), holding the engine back until a game is installed, engine upgrades, status reporting. → *MVP goal 3*

**After the MVP: relays**
8. [x] **Manager:** relay table and migration, admin-only relay CRUD and registration (`/api/admin/relays`), relay API, relay port allocation, node assignment, the generated compose file, DNS for relayed servers, admin UI pages.
9. [x] **Relay v1:** register, heartbeat, tunnel certificate, TLS tunnel server, UDP channel with MAC, UDP listeners and sessions, plain HTTP reverse proxy over the tunnel, Traefik HTTP-provider endpoint, status reporting.
10. [x] **Agent relayed mode:** tunnel certificate, mutual-TLS tunnel client (HTTP streams and UDP sessions), reconnect with backoff, `host-gateway` in the install command.
10a. [x] **Relay-only access** (§11): every node behind a relay, no published ports, the tunnel reaches containers on the `luanti` network.

**After the relays: Postgres storage and backups** (§10)

11. [ ] **Postgres sidecar:** `server.storage_backend` and `db_password`, the per-server network, the `db-{shortid}` container with health-gated engine start, merging the backend keys into `world.mt`, db status reporting, mtui against Postgres.
12. [ ] **Jobs:** the `job` table, jobs in the desired state, job ids remembered on the agent, presigned S3 URLs from the manager, job progress in the UI.
13. [ ] **Backups:** scheduled and manual `pg_dump` snapshots to S3, retention, restoring a snapshot.
14. [ ] **SQLite export and import:** export via a temporary database and the engine's `--migrate`, import with a database swap and rollback, converting a SQLite server to Postgres, database major upgrades.

Explicitly out of scope for the MVP: billing, backups/S3, restore, custom domains, matterbridge, metrics, mail. Storage and backups follow after the relays (§10).

## 9. Verification
- **Reconciler end-to-end:** `go test -tags e2e ./agent/reconcile/` runs the reconciler against the real docker daemon and images, in a container that attaches itself to the `luanti` network like the agent (see the comment in `e2e_test.go` for the `docker run` line): mtui answers by name, an embedded game starts the engine without restarts and it answers a client handshake by name, removal cleans up.
- **Unit and DB tests:** `go test ./... -p 1` against postgres in docker-compose. Cover repos, port allocation, token hashing and verification, desired-state assembly, and the reconcile planner (diff between desired and actual, including engine upgrades) with a fake docker client, including the "no game installed yet" case.
- **Agent API contract:** httptest-based tests that run the real manager router against the real agent client from `agentapi`.
- **End-to-end (manual, dev compose):**
  1. `docker compose up` (postgres + manager with `DNS_PROVIDER=none`), then log in locally and through one OAuth provider.
  2. Promote yourself with `ADMIN_USERS`, create a relay and start it with the dev compose `relay` profile, create a node behind it, copy the command and run it against the local docker. Check that the node turns ONLINE, that the `luanti` network exists and that the agent's container is attached to it.
  3. As a user, create a server. Check that the agent starts the `mtui-*` container and reports `SETUP`. Install a game in mtui and check that the agent then starts the `engine-*` container, that mtui shows the running engine (players, chat) through its mod, that a Luanti client can connect through the relay at `localhost:<port>` (UDP), and that mtui is reachable through Traefik (`scripts/e2e-relay.sh` automates this).
  4. Change the engine version and check that the agent recreates only the engine container and the world is kept. Restart the engine from mtui and check that docker brings it back.
  5. Delete the server and check that the containers are removed and the row is gone. Restart the agent and check that it reconnects without re-registering.
  6. As a non-admin user, check that `/api/admin/nodes` (and later `/api/admin/relays`) answers 403 for GET and POST, and that the admin pages redirect away.
- **Relay tests:**
  - unit: relay port allocation, relay desired-state assembly, Traefik config generation, `tunnelproto` framing, datagram MAC checks, fingerprint pinning, UDP session expiry
  - tunnel: in-process tests with a real relay and a real agent tunnel client against a UDP echo server and an HTTP test server, including WebSocket upgrades, reconnects, rejected certificates on both sides (wrong relay fingerprint, unknown agent), forged UDP datagrams, and a key rotation on either side
  - API contract: httptest tests for the relay endpoints, like the agent's
  - end-to-end in dev compose (no kernel features are needed, so this runs locally): `scripts/e2e-relay.sh up` starts its own compose project with the relay and Traefik (sharing the relay's network namespace, without ACME), creates the local node behind the relay, creates a server and checks that a Luanti client handshake works via `localhost:{port}` and that mtui answers through Traefik for `https://world.luanti.local:8443/`. `scripts/e2e-relay.sh down` cleans up.
  - end-to-end with real NAT (manual, two machines): the relay on a public VM, the node behind NAT. Check that players can join via `{fqdn}:{port}`, that `https://{fqdn}/` serves mtui with a valid certificate, and that moving the node to another relay closes the old listeners, the Traefik routers and the tunnel.

## 10. Postgres storage and backups (post-MVP)
Luanti can keep all four of its stores in Postgres: the map, players, auth and mod storage (`backend`, `player_backend`, `auth_backend`, `mod_storage_backend = postgresql`, with `pgsql_connection`, `pgsql_player_connection`, `pgsql_auth_connection` and `pgsql_mod_storage_connection` in `world.mt`). The official engine image already supports this: `ghcr.io/luanti-org/luanti` (checked with 5.18.1) links `libpq` and `libsqlite3` and has `--migrate`, `--migrate-players`, `--migrate-auth` and `--migrate-mod-storage`, which convert each store between SQLite and Postgres in both directions. Exports and imports are built on these flags, so the hosting never has to follow changes to Luanti's database schemas.

### Placement: one Postgres container per server
- Each Postgres server gets its own **db container `db-{shortid}`**, created and owned by the agent like the engine and mtui:
  - image `{DB_IMAGE}:{db_version}` (agent env `DB_IMAGE`, default `postgres`; manager env `DEFAULT_DB_VERSION`, e.g. `17-alpine`)
  - data in `/data/servers/{id}/postgres`, next to the world dir and **not inside it**, so mtui's file browser and the engine's mods cannot read the database files
  - env `POSTGRES_USER=luanti`, `POSTGRES_DB=luanti`, `POSTGRES_PASSWORD` (= `server.db_password`)
  - small-instance settings passed as flags (e.g. `shared_buffers=64MB`, `max_connections=20`) and lower autovacuum thresholds, since the `blocks` table is mostly rewrites of `bytea` values and bloats quickly
  - labelled `luanti-hosting.role=db`, restart policy `unless-stopped`, a `pg_isready` healthcheck, no published port
- **Per-server network `srv-{shortid}`** (docker `internal`, no outside access): the db container joins only this network, with the alias `postgres`. The engine and mtui join it in addition to `luanti`. The connection string is the same for every server (`host=postgres user=luanti dbname=luanti password=…`), and other servers' containers cannot reach the database at all.
- **Why per server and not one per node:** strong isolation without roles and grants, a crash or bloat stays within one server, deleting a server deletes everything, and moving a server between nodes later moves one directory. The cost is roughly 30–50 MB of RAM and one more container per server.
- **Startup order:** the agent creates the db container first and creates the engine only once it is healthy (and, as before, once a game is installed). A db container that is not healthy keeps the server in `STARTING` with the message "waiting for database".
- **`world.mt` ownership:** for Postgres servers the agent **merges** the four backend keys and the four `pgsql_*` connection keys into `world.mt` on every reconcile, and leaves `gameid` and all other keys alone. An edit in mtui therefore cannot point the engine at another database. The storage settings are part of the engine's spec hash, so a change recreates the engine.
- **mtui** joins the server network and reads the same connection keys from `world.mt` (mtui's database library, luanti-golang/mtdb, supports SQLite and Postgres). Login, the player list and mod storage have to be tested against Postgres.
- **SQLite stays the default.** Postgres is chosen per server at creation (`storage_backend`). Changing it later is a migration job (see below). SQLite servers get no db container and no server network.
- **Status:** the agent reports the db container separately (`db:{state, image}`), like mtui. A server is shown as down when its database is down, since the engine cannot run without it.
- **Removal:** the db container and the `srv-{shortid}` network are removed with the engine and mtui. With `purge_data=true` the agent also deletes `/data/servers/{id}/postgres`. Without it, the whole `/data/servers/{id}` (world and database) moves to `/data/trash/{id}-{ts}`.
- **Database major upgrades:** a new `db_version` with the same major only recreates the container. A new major cannot start on the old data directory, so it runs as an upgrade job: dump with the old image, restore into a fresh data directory with the new one, swap the directories, keep the old one for rollback.

### Data model and protocol additions
| table | key columns |
|---|---|
| `server` (new columns) | storage_backend (SQLITE3/POSTGRESQL), db_version, db_password, db_state, db_image |
| `job` | id, server_id, user_id, type (BACKUP/EXPORT/IMPORT/MIGRATE/DB_UPGRADE), state (PENDING/RUNNING/DONE/ERROR), progress, message, object_key, size, sha256, created, started, finished |

- `db_password` is generated by the manager (like `jwt_key` and `mtui_mod_key`) and sent in the desired state, so the agent keeps no state of its own and a server can be moved or rebuilt from the manager's data.
- Desired state per server gains `storage: {backend, db_version, db_password}` and `jobs: [{id, type, upload_url?, download_url?}]`. Jobs travel in the desired state, so they wake the agent through the normal revision bump.
- The agent writes each finished job id to `/data/servers/{id}/jobs/{job_id}` and never runs a job twice, so reconcile stays idempotent across agent restarts. Status reports carry `jobs: [{id, state, progress, message, size, sha256}]`.
- **S3 without credentials on nodes:** the manager holds the S3 credentials and puts **presigned URLs** into each job: a PUT URL for the agent to upload a snapshot or export, a GET URL for the agent to fetch an import. Users download exports and upload imports through presigned URLs from the manager too, so world files never pass through the manager. Manager env: `S3_ENDPOINT`, `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_REGION`.
- Jobs on servers whose node is OFFLINE stay PENDING. Only one job per server runs at a time.

### Backups: native snapshots
- A **snapshot** is `pg_dump -Fc luanti`, run by the agent with `docker exec` in the server's db container and streamed straight to the presigned URL. `pg_dump` reads one consistent snapshot while the server keeps running, so there is no downtime.
- The manager schedules snapshots (e.g. daily) and users can start one by hand. Retention: the last N snapshots plus one per week, set per server. The manager deletes expired objects.
- **Restoring a snapshot:** stop the engine (state `RESTORING`), `pg_restore` into a new database `luanti_new`, rename `luanti` to `luanti_old` and `luanti_new` to `luanti` (no open connections while the engine is stopped), start the engine. `luanti_old` is dropped after 7 days or when the user confirms.
- Snapshots contain only the database. Game, mods and other files in the world dir are part of the SQLite export, not of the snapshot.

### Export: Postgres to a SQLite world, without downtime
1. `pg_dump -Fc` the server's database and `pg_restore` it into a temporary database `luanti_export_{ts}` in the same db container.
2. Make a scratch world dir whose `world.mt` points all four backends at the temporary database.
3. Run a one-off container from the **server's own engine image** on the server network:
   ```
   luantiserver --world /w --migrate sqlite3
   luantiserver --world /w --migrate-players sqlite3
   luantiserver --world /w --migrate-auth sqlite3
   luantiserver --world /w --migrate-mod-storage sqlite3
   ```
   `--migrate` rewrites `world.mt` to SQLite when it succeeds, so the scratch dir is then a valid SQLite world.
4. Add `game/`, `worldmods/`, other files mods wrote into the world dir, and `minetest.conf` without secrets (no mtui key, no `secure.http_mods` entry for mtui).
5. Tar it, upload it to the presigned URL, report size and sha256, drop the temporary database and the scratch dir.

The result is an ordinary Luanti world: it runs in singleplayer, on any other host, or as an import here. Using the same engine version as the server keeps the SQLite schema matching what the user runs.

### Import: a SQLite world to Postgres
1. **Fetch and check** the tarball: size limits, no absolute paths or `..` when extracting, `PRAGMA integrity_check` on every `.sqlite` file. The uploaded `world.mt` is not trusted: only `gameid` is taken from it, all backend and connection keys are dropped.
2. **Stop the engine** (state `RESTORING`).
3. **Load** into a new database `luanti_new`: a one-off engine container on a scratch world (SQLite as source, the new database as target) runs `--migrate postgresql`, `--migrate-players postgresql`, `--migrate-auth postgresql` and `--migrate-mod-storage postgresql`.
4. **Swap** the databases as for a snapshot restore and copy the non-database files into the world dir.
5. **Start**: the agent merges the `world.mt` keys again and starts the engine. `luanti_old` is kept for rollback.

- **Converting a SQLite server to Postgres** (`MIGRATE` job) is the same flow with the server's own world dir as source: the agent creates the db container, migrates, switches `world.mt` and keeps the `.sqlite` files as `*.sqlite.pre-postgres` until the user removes them. Converting back to SQLite is an export applied in place.
- An import into a SQLite server just replaces the world files and needs no migration.
- If `--migrate` turns out too slow for maps of several GB (it inserts one block at a time), a later optimisation is bulk-loading `blocks` with `COPY`. Measure first.

### Frontend
- *Create server*: storage (SQLite default, or Postgres).
- *Server detail*: a **Backups** tab with snapshots (create, download, restore, delete), exports (create, download), import (upload a world tarball), "convert to Postgres", and the running job with its progress.
- *Admin*: S3 settings check and storage use per server.

### Verification
- **Unit and DB tests:** job assembly in the desired state, presigned URL generation, retention, the reconcile planner with db containers (startup order, `world.mt` merging, removal and trash).
- **Reconciler end-to-end** (`-tags e2e`): a Postgres server starts its db container, then the engine, and writes map blocks into Postgres. A snapshot, a restore, an export and a re-import of that export round-trip a placed node and a player's inventory. An export opens as a normal world with the plain engine image.
- **Isolation:** a container on another server's network cannot reach `postgres` of a different server.

## 11. Relay-only access
Every connection from players and browsers goes through a relay; there is no direct access to nodes.

### What changed
- **Data model** (migration `04_relay_only`): `node.relay_id` and `server.relay_id` are NOT NULL. The node's port range is gone. `server.port` is the public port on the relay (the old `relay_port`), unique per relay. `relay.http_enabled` is gone: mtui is only reachable through Traefik, so HTTP routing is always on and an ACME email is always required. Direct nodes and their servers could not be carried over and are dropped by the migration.
- **Manager:** a node is created behind a relay and can only move to another one. Servers are placed only on nodes whose relay has registered and is not disabled. Addresses, DNS and the desired states have a single path: the relay. Nodes get no DNS records.
- **Agent** (protocol version 2): no published ports and no `host.docker.internal`. The agent attaches its own container to the `luanti` network and dials `engine-{shortid}:{port}` and `mtui-{shortid}:8080`. The tunnel certificate is created on the first start. `PUBLIC_IPV4/6` and `TUNNEL_TARGET_HOST` are gone. mtui runs with `COOKIE_SECURE=true`.
- **Relay:** unchanged, except that its routes no longer carry a `target_port`.

### Impact
- Gains: nodes need no inbound ports and no public address; mtui is never exposed over plain HTTP; one code path for ports, addresses and DNS; announcements name the relay's address and the port players use.
- Costs: the relay is a single point of failure for its servers (no failover yet); player IPs are lost on every server, so Luanti IP bans don't work anywhere; every packet takes the detour through the relay, which costs latency, bandwidth and relay CPU; the relay sees mtui traffic in clear text for every server; even a single-host setup needs a relay (it can run on the node itself, see the dev compose file); without a domain suffix there is no mtui.
- Moving a node to another relay gives all its servers new public ports, so their engines restart.
