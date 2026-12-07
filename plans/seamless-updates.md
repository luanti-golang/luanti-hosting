# Seamless agent and relay updates for game traffic (UDP)

Status: plan, not scheduled. Date: 2026-12-04. Step 3 is replaced by the relay-client
([relay-client.md](relay-client.md)), built: the tunnel no longer lives in the agent, so an agent
update leaves game traffic alone. Steps 1 and 2 still apply, inside the relay-client.

## Context

`docs/architecture.md` → Trade-offs says it outright: "an agent update drops its tunnel for a few
seconds, so the players on that node are disconnected; a relay update interrupts every server behind
it". The few seconds of lost packets are not what kicks players. Luanti resends reliable packets and
only times a peer out after about 30 s. **What kicks them is that the engine sees the player come
from a new address.** A Luanti server identifies a peer by its source `ip:port` and ignores packets
from any other address. Today every update changes that address:

| event | what is lost | code |
|---|---|---|
| any tunnel reconnect (relay restart, network blip) | the agent closes every per-session engine socket, so new sockets get new source ports | `agent/tunnel/tunnel.go` `link.close()`; sessions live on `link`, not on `Client` |
| relay restart | the relay's session table (player addr → id) is in memory only, and ids are sequential from 1 | `relay/udp/udp.go` `Forwarder.sessions`, `newIDLocked` |
| relay restart while the manager is unreachable | no listeners at all: `reconcile` needs a desired state, and the last one is in memory only | `relay/relay.go` `reconcile` |
| agent update | the new container gets a new IP on the `luanti` network, and new source ports | `selfupdate` swaps containers; `agent/reconcile` attaches the agent with a dynamic IP |
| agent reconnect after a restart | backoff 1, 2, 4, 8 s… can add up to more than the gap itself | `agent/tunnel/tunnel.go` `run` |

The goal: the engine sees the same `agent-ip:port` for each player across updates, and the gap stays
well below Luanti's peer timeout (target < 10 s). The relay side already keeps the player's address,
because the public port and the player do not change.

## Approach, in shippable steps

Each step helps on its own. Order: relay-side steps before agent-side ones, as with every rollout
(relays are updated first).

### Step 1: agent sessions survive tunnel reconnects (agent only)

- Move `sessions map[sessionKey]*udpSession` and its expiry from `link` to `Client`
  (`agent/tunnel/tunnel.go`). `link.close()` closes only the tunnel UDP socket. `replies` sends
  through the *current* link (`Client.link` under `mu`) and drops packets while disconnected.
- Key the sessions by `(relayEpoch, server, id)`, see step 2. While the relay sends no epoch
  (tunnel v1), drop all sessions on reconnect, as today, so ids a restarted relay gives out again
  cannot reach another player's engine socket.
- Fast reconnect: when a connection that was stable drops, retry every 500 ms for 30 s before
  falling back to the exponential backoff in `run`.
- This fixes network blips right away. Once step 2 is in, it also fixes relay updates.

### Step 2: the relay keeps its sessions across restarts (relay plus tunnel v2)

- **Session epoch:** a random 64-bit value persisted in `/data/relay/udp-sessions.json` together
  with the table (public port, player addr, id, last seen). Write it on shutdown (ctx cancel from
  SIGTERM; the helper allows 30 s) and every 5 s. On start, load the entries younger than
  `SessionTTL`. If the file is missing or unreadable, generate a new epoch. New session ids become
  random rather than sequential (`newIDLocked`), so a lost table cannot reuse live ids.
- **Tunnel v2 via ALPN**, as `docs/architecture.md` → Protocols already foresees: the agent offers
  `lht/2` and `lht/1`, and the relay picks one. A v2 hello adds `epoch(8)` after the key
  (`tunnelproto/stream.go` `Hello`, `WriteHello`, `ReadHello`; `cert.go` sets `NextProtos`). An
  agent that offers nothing speaks v1, as today. A relay restart then looks to the agent like a
  reconnect with the same epoch, so it keeps its sessions (step 1).
- **Persist the last desired state** (`/data/relay/desired-state.json`). On start, apply it before
  the first manager call, so the tunnel endpoint and the UDP listeners are up within a second of the
  container starting, even when the manager is down. The manager's answer replaces it as usual.
- Shutdown order in `relay.Run`: stop accepting, write the session table, close the listeners.
  Keep it well under a second, because the helper waits for the old relay to stop before it starts
  the new one.

### Step 3: the agent keeps its address across updates (agent plus selfupdate)

The agent's IP on `luanti` is dynamic. Docker allows a fixed IP only on networks created with a
user-set subnet, and recreating `luanti` would disrupt every engine. Instead, **move the agent's
network namespace into a long-lived anchor container**:

- `luanti-agent-net`: the agent image running a new `netns-anchor` subcommand (blocks until
  SIGTERM; no docker socket, no mounts). It is attached to the default bridge (outbound to the
  manager and relay) and to `luanti`. It is never updated, because it runs no code that matters.
- The agent runs with `NetworkMode: container:luanti-agent-net`. Its address on `luanti`, and with
  it the engine-facing source IP, then outlives every agent container.
- **Persist the session ports:** `/data/agent/udp-sessions.json` stores `epoch, server, id → local
  port`, written on shutdown and every 5 s. When a datagram arrives for a known session, the new
  agent binds that local port again (`net.DialUDP` with `laddr`). If the bind fails, it falls back
  to a fresh port, and that player reconnects as today.
- **Migration, without changing the install command:**
  - Agent bootstrap (`agent/reconcile`, next to the `luanti` network setup) creates the anchor if it
    is missing.
  - When the running agent launches a helper, it passes a new optional flag `--join-netns
    luanti-agent-net` (`selfupdate.Controller.launch`; `Main` parses it).
  - `successorSpec` (`selfupdate/replace.go`) then sets `NetworkMode: container:<anchor>` and drops
    `NetworkingConfig`, hostname and port bindings, which docker rejects in that mode.
  - Adding an optional flag keeps the helper's flag contract. A node migrates on the first update
    *after* the version that brings this. That one update still interrupts players once.
- Rollback restores the old container exactly, migrated or not.
- The agent's own network bootstrap (`AGENT_CONTAINER` attach) must skip itself when it runs in
  container mode, and attach the anchor instead.

### Step 4 (optional, separate decision): defer updates while players are online

Cheap and independent of the rest: the agent (open sessions) and the relay (`Forwarder.Sessions()`)
put off a pending update while players are connected, up to a maximum (e.g. 24 h). They report
`UPDATE_DEFERRED` in the heartbeat, and Admin → Updates gets a "force" action. Worth doing only if
steps 1–3 turn out not to be enough.

Not proposed: zero-gap socket handoff (SCM_RIGHTS between the old and new process with
start-before-stop). It would need the helper's order reversed, and with the steps above the gap is
already harmless.

## Critical files

- `agent/tunnel/tunnel.go`: session ownership, epoch keying, fast reconnect, port persistence
- `relay/udp/udp.go`: random ids, load and save the table, epoch
- `relay/relay.go`: persisted desired state, startup before the manager answers, shutdown order
- `relay/tunnel/tunnel.go`, `tunnelproto/stream.go`, `tunnelproto/cert.go`: ALPN, hello v2 with the epoch
- `selfupdate/main.go`, `controller.go`, `replace.go` (`successorSpec`): `--join-netns`
- `agent/reconcile/reconcile.go`, `agent/update.go`, `cmd/agent`: anchor bootstrap, `netns-anchor` subcommand
- `docs/architecture.md`: Relay, Tunnel, Updates, Protocols (v2), and the Trade-offs line on interrupted play

## Risks to check early

- **Luanti's peer timeout and its address check:** confirm in the engine source (`src/network/`) for
  the engine versions we run, to fix the gap budget.
- **ARP on `luanti`:** with the anchor, the IP and MAC do not change. Without it, the problem would
  be IP drift, which the anchor avoids.
- **Docker restart ordering** for `container:` network mode after a host reboot. If the anchor
  restarts on its own, the agent's netns is dead: the agent must notice (the tunnel or the engine
  sockets fail) and exit, so its restart policy rejoins the anchor.
- **Relay on Traefik's docker network** (ports published by docker, not host mode): the new relay
  container gets a new IP. Whether docker flushes the UDP conntrack entries that point to the old
  one decides whether players come back after a relay update. Test it. If docker does not flush
  them, document the limitation for that variant.

## Verification

- Unit and in-process tests (existing patterns in `agent/tunnel/tunnel_test.go`,
  `relay/tunnel/tunnel_test.go`, `relay/udp/udp_test.go`):
  - a UDP echo "engine" records each peer's source address; restart the relay `Server`/`Forwarder`
    from the persisted file and check that the engine sees the same source address and the session
    carries on
  - same with the agent `Client` restarted from its file
  - v1/v2 ALPN combinations
  - an epoch change drops the sessions
  - random ids never collide with loaded ones
- `go test -tags e2e ./selfupdate/`: swap a container that has `--join-netns`, check that the anchor
  IP stays and that rollback restores it; migrate a plain container into netns mode.
- `scripts/e2e-relay.sh`: add an "update under load" check. A client sends a numbered stream
  through the relay to an echo engine that logs peer addresses. Trigger a relay update, then an
  agent update. Assert one peer address per client and a gap < 10 s.
- Manual: a real Luanti client connected to a server through the relay stays in game during an
  agent update, then a relay update (Admin → Updates, a one-node override first).
- `go test ./...`, `go vet`, the integration test container.
