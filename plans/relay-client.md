# relay-client: a per-server tunnel container in place of the agent's tunnel

Status: built (2026-12-07). The current state is in [docs/architecture.md](../docs/architecture.md).

## Context

Today the agent process holds the node's relay tunnel (`agent/tunnel`) and proxies UDP to
`engine-{id}` and TCP to `mtui-{id}` itself. So every agent update (or crash) drops the tunnel and
gives every player new source addresses, which kicks them (see `plans/seamless-updates.md`).
A new **relay-client** container per server, next to `engine-{id}` and `mtui-{id}`, takes over the
tunnel and the proxying. The agent only creates, configures and observes it. An agent update then
leaves game traffic alone, which makes step 3 of the seamless-updates plan (netns anchor) moot.

Decisions (from the user): one relay-client **per server**; configured by the agent **through files**
(no credentials, no manager access); recreated by the agent only when the relay-client itself changes.

## Design

### Identity and the relay (tunnel protocol v2, no manager/DB change)

- Every relay-client presents the **node's** tunnel certificate (`/data/agent/tunnel.key`, mounted
  read-only). The manager, the fingerprint in the heartbeat and the relay's `SetNodes` stay as
  they are. All relay-clients of a node are in one trust domain anyway.
- New: one node can have **many tunnels**, one per server. After reading the hello, a v2 client
  writes a **claim**: `version(1) count(1) [len(1) server_id]...` (one id for the relay-client).
  The relay checks every id is a server routed to that node (from `UDPRoutes`/HTTP routes of the
  desired state) and drops the connection otherwise.
- **Versioning by ALPN**, as the architecture doc already plans: `tunnelproto/cert.go` client offers
  `lht/2`, relay server offers `lht/2`, `lht/1`. A client offering nothing (today's agent) gets v1
  and serves the whole node, as now. A relay-client that finds the relay speaks only v1 (old relay)
  reports `relay too old for relay-client (tunnel v1)` in its status and retries with backoff.
  Rollout order stays manager → relays → agents.
- `relay/tunnel/tunnel.go`:
  - `conns map[string]*conn` → keyed by node, holding a node-wide (v1) conn and
    `servers map[string]*conn` (v2 claims). A new claim for the same server replaces the old conn
    (reconnect), like today's per-node replacement.
  - `conn(nodeID, serverID)`: the server's conn, else the node-wide one. Used by `OpenStream` and
    `SendDatagram` (signatures unchanged, so `relay/udp` and `relay/httpproxy` stay untouched).
  - `handleDatagram`: `AgentData` from a v2 conn is accepted only for its claimed servers.
  - `SetNodes`: closes all conns of a removed node / changed fingerprint, as now. New
    `SetServers(map[serverID]nodeID)` from `relay/relay.go` reconcile closes claims for servers that
    left the node.
  - `Status()`: per node, `Connected` if any conn is up, `Since` the oldest, rx/tx summed (per-node
    counters stay shared, so the manager's view is unchanged).
- `tunnelproto/stream.go`: `WriteClaim`/`ReadClaim`, protocol constants for v2; tests in
  `tunnelproto/tunnelproto_test.go`.

### The relay-client program

- Runs from the **agent image** as a new subcommand: `cmd/agent/main.go` dispatches
  `relay-client` like it already does `self-update`. No separate Dockerfile or image.
- Code: move `agent/tunnel` → `relayclient/tunnel` (it is no longer the agent's) and add a
  `Claim []string` option to `tunnel.Client` (ALPN v2 + claim after the hello; unchanged v1 path
  kept for tests). New package `relayclient/`:
  - Config from env: `CONFIG_DIR` (default `/relay-client`), `TUNNEL_KEY` (default `/tunnel.key`).
  - Loop: every 2 s read `{CONFIG_DIR}/desired.json`
    `{server_id, relay: {endpoint, cert_fingerprint}, engine, ui}` (only on mtime/content change),
    call `tunnel.Client.Apply(relay, {server_id: {Engine, UI}})`. Missing/invalid file → tunnel
    closed, logged.
  - Writes `{CONFIG_DIR}/status.json` `{connected, since, error, updated}` atomically (temp file +
    rename, reuse the pattern in `relay/updater/files.go`) on change and every 15 s.
  - Exits cleanly on SIGTERM (closes the tunnel).
- `relayclient.Revision` (int constant): bumped whenever the relay-client's behaviour changes. It
  is what the agent hashes into the container spec, not the image tag (see below).

### The agent

- `agent/reconcile/reconcile.go`:
  - `RoleRelayClient = "relay-client"`, `RelayClientName(id) = "relay-client-{shortid}"`.
  - `relayClientSpec(s)`: image from `Config.RelayClientImage`, `Cmd: ["relay-client"]`, network
    `luanti` (reaches `engine-{id}` / `mtui-{id}` by name, and the relay outbound), mounts
    `/data/servers/{id}/relay-client` → `/relay-client` and the node's tunnel key → `/tunnel.key`
    read-only, proxy env like mtui's, labels as the others.
  - `ensure()`: after mtui, write `desired.json` (only if content changed; atomic) then
    `ensureContainer(relayClientSpec)`. Created even before the engine exists (mtui is reachable
    during SETUP).
  - The relay-client's spec hash must ignore the image: `ensureContainer` gets the spec with
    `Image` replaced by `relay-client-rev-{Revision}` for hashing (small helper, e.g. a
    `HashImage` field on `docker.ContainerSpec` that `specHash` prefers when set). So an agent
    update does **not** recreate relay-clients; a bumped `Revision` does.
  - `remove()`: also removes `relay-client-{id}`. The data dir move/purge already takes its config dir.
  - The desired relay is per node; `Apply` gets `ds.Relay` (pass it into `Reconciler.Apply` or set it
    on the reconciler). Nil relay → `desired.json` without relay → relay-client keeps the tunnel closed.
- `agent/docker/docker.go`: `Mount.ReadOnly bool` → `mount.Mount{ReadOnly: ...}`.
- Image: `Config.RelayClientImage` from `RELAY_CLIENT_IMAGE`; if empty, the agent inspects its own
  container (`cfg.Container`) once at start and uses its image **id** (`sha256:...`, present
  locally, so `EnsureImage` needs no pull and a moving tag cannot drift). Without either, reconcile
  reports the server as `ERROR("relay-client image unknown: set RELAY_CLIENT_IMAGE")`.
- `agent/agent.go`:
  - Keep `ensureTunnel`'s certificate part (load/create `tunnel.key`, report the fingerprint);
    drop the in-process `tunnel.Client`, `applyTunnel`, `TunnelTarget`/`TunnelTimings` config hooks.
  - Heartbeat `Tunnel`: aggregate the servers' `status.json` (connected if every present server's
    relay-client is connected and fresh, i.e. `updated` < 45 s; `Since` the newest connect).
    `agentapi.TunnelInfo` stays as it is.
  - `bootstrap`: the agent no longer needs to be on `luanti`; drop `ConnectContainer` (keep
    `EnsureNetwork`; `AGENT_CONTAINER` stays for self-update and the image lookup).
- `agentapi.ManagedContainer.Role` comment: `engine | ui | relay-client` (the manager just shows it;
  check `manager/` for role switches, e.g. in the node detail UI, and add the new role there).

### Migration of a running node

An updated agent creates the relay-clients on its first reconcile. Its own process no longer dials
the relay, so the old node-wide v1 tunnel disappears with the old agent container; the v2 claims
take over per server (the relay prefers a server's own conn anyway). One reconnect for players,
once. Old relays (v1 only): relay-clients report "relay too old" until the relay is updated, which
is why relays go first.

### Docs

- `docs/architecture.md`: agent section (per-server `relay-client-{id}`), Tunnel (v2: ALPN, claim,
  many tunnels per node), Updates (relay-clients are not touched by agent updates; `Revision`),
  Trade-offs line about agent updates interrupting play.
- `README.md` component list; `plans/seamless-updates.md`: note that step 3 is replaced by this.

## Critical files

- new: `relayclient/relayclient.go`, `relayclient/tunnel/` (moved from `agent/tunnel`, + claim/ALPN)
- `cmd/agent/main.go` (subcommand)
- `tunnelproto/stream.go`, `tunnelproto/cert.go` (claim, ALPN)
- `relay/tunnel/tunnel.go`, `relay/relay.go` (per-server conns, `SetServers`)
- `agent/agent.go`, `agent/config.go`, `agent/reconcile/reconcile.go`, `agent/docker/docker.go`
- tests: `agent/agent_test.go` (currently drives the in-process tunnel; rewrite against the
  relay-client package or the reconcile spec), `relay/tunnel/tunnel_test.go`,
  `agent/reconcile/reconcile_test.go`, `scripts/e2e-relay.sh`
- docs as above

## Verification

- `go build ./... && go vet ./... && go test ./...`
- Unit/in-process tests:
  - `relay/tunnel`: two v2 clients with the same node cert claiming different servers each get
    their own UDP and HTTP traffic; a claim for a server not on the node is rejected; a v1 client
    still serves the whole node; a v2 claim wins over the v1 conn; reconnect replaces the claim.
  - `relayclient`: desired.json change → reconnect to the new endpoint; status.json reflects
    connect/disconnect; v1-only relay → "relay too old" status.
  - `agent/reconcile`: relay-client spec (mounts, read-only key, cmd), hash unchanged when only the
    image changes, changed when `Revision` changes; removal removes it.
- `scripts/e2e-relay.sh up`: UDP probe (`scripts/luanti-probe.py`) and mtui over HTTPS still work;
  `docker ps` shows `relay-client-*`; restart the agent container (`docker restart`) while the probe
  runs and check the UDP session keeps its source address (no reconnect).
- `docker compose run --rm integration-test`.
