# relay-client: architecture overview

Status: overview of the plan in [relay-client.md](relay-client.md), built 2026-12-07. Date: 2026-12-06.
The current architecture is in [docs/architecture.md](../docs/architecture.md); this page shows only
what the relay-client changes and how the parts fit together afterwards.

## In one sentence

The tunnel to the relay moves out of the agent process into one **relay-client** container per
server, so the agent becomes a pure control-plane process and its updates no longer touch game
traffic.

## Before and after

Today the agent is in the data path: every game datagram and every mtui request passes through the
agent process.

```mermaid
flowchart LR
    player([player]) -- UDP --> relay
    browser([browser]) -- HTTPS --> traefik[Traefik] --> relay
    subgraph node [node]
        agent[agent<br/>control + tunnel]
        engine[engine-id]
        mtui[mtui-id]
    end
    relay[relay] == "1 tunnel per node (v1)" ==> agent
    agent -- UDP --> engine
    agent -- HTTP --> mtui
    agent -. "REST (poll)" .-> manager[(manager)]
    relay -. "REST (poll)" .-> manager
```

With the relay-client, the agent only manages containers; each server has its own tunnel:

```mermaid
flowchart LR
    player([player]) -- UDP --> relay
    browser([browser]) -- HTTPS --> traefik[Traefik] --> relay
    subgraph node [node]
        agent[agent<br/>control only]
        subgraph s1 [server A]
            rcA[relay-client-A] --> engineA[engine-A]
            rcA --> mtuiA[mtui-A]
        end
        subgraph s2 [server B]
            rcB[relay-client-B] --> engineB[engine-B]
            rcB --> mtuiB[mtui-B]
        end
    end
    relay == "tunnel v2, claim A" ==> rcA
    relay == "tunnel v2, claim B" ==> rcB
    agent -. "creates, configures via files,<br/>reads status" .-> rcA
    agent -.-> rcB
    agent -. "REST (poll)" .-> manager[(manager)]
    relay -. "REST (poll)" .-> manager
```

What does not change: the manager, its database and API, the relay's public ports, DNS, Traefik,
the engine and mtui containers, and the pull model (nothing connects *into* a node).

## Responsibilities

| part | before | after |
|---|---|---|
| **agent** | registration, heartbeat, reconcile, self-update, **tunnel and UDP/HTTP proxying** | registration, heartbeat, reconcile, self-update; owns `tunnel.key`; writes each relay-client's `desired.json`, aggregates their `status.json` into the heartbeat |
| **relay-client-{id}** | — | one tunnel to the relay for one server; proxies UDP to `engine-{id}` and HTTP to `mtui-{id}`; no docker socket, no manager credentials |
| **relay** | one tunnel per node | per node: an optional v1 conn plus one v2 conn per claimed server; routes to the server's conn, else the node's |
| **manager** | — | unchanged |

## The relay-client container

```mermaid
flowchart TB
    subgraph host [node host]
        keyfile[/"/data/agent/tunnel.key"/]
        subgraph dir ["/data/servers/{id}/relay-client/"]
            desired[/desired.json/]
            status[/status.json/]
        end
    end
    agent[agent] -- writes --> desired
    agent -- reads --> status
    agent -- "creates and owns" --> keyfile
    rc["relay-client-{id}<br/>agent image, cmd relay-client<br/>network luanti"]
    keyfile -- "mounted read-only at /tunnel.key" --> rc
    desired -- "polled every 2 s" --> rc
    rc -- "written on change and every 15 s" --> status
```

- **Image:** the agent image with the subcommand `relay-client` (as with `self-update`); by default
  the agent's own image id, or `RELAY_CLIENT_IMAGE`.
- **Input** `desired.json`: `{server_id, relay: {endpoint, cert_fingerprint}, engine, ui}`. No relay
  → the tunnel stays closed.
- **Output** `status.json`: `{connected, since, error, updated}`, written atomically.
- **Identity:** the node's tunnel certificate. The relay already trusts its fingerprint, so the
  manager needs no change; all relay-clients of a node share one trust domain.
- **Network:** `luanti`, which reaches `engine-{id}` and `mtui-{id}` by name and the relay outbound.
  The agent no longer needs to join `luanti`.
- **Lifetime:** recreated only when `relayclient.Revision` changes. Its spec hash uses
  `relay-client-rev-{Revision}` in place of the image, so an agent update leaves it running.

## Tunnel protocol v2

Versions are negotiated through TLS ALPN. A client that offers nothing speaks v1, as today.

```mermaid
sequenceDiagram
    participant RC as relay-client-{id}
    participant R as relay
    RC->>R: TLS 1.3, node certificate, ALPN lht/2
    R->>R: fingerprint matches a node it serves?
    R-->>RC: ALPN lht/2 selected
    R->>RC: hello (LHT, version, conn id, UDP key)
    RC->>R: claim: version, count=1, server_id
    R->>R: server routed to this node?<br/>else drop the connection
    Note over RC,R: yamux (HTTP streams) and the UDP channel,<br/>as in v1, but only for the claimed server
    R->>R: replace an older conn for the same server
```

| client \ relay | relay v1 (old) | relay v2 |
|---|---|---|
| **old agent** (in-process tunnel, no ALPN) | v1, node-wide, as today | v1, node-wide |
| **relay-client** (offers `lht/2`) | refused: status `relay too old for relay-client (tunnel v1)`, retries with backoff | v2, per server |

So the rollout order stays manager → relays → agents.

How the relay picks a connection for a server:

```mermaid
flowchart LR
    pkt["datagram or HTTP stream<br/>for (node, server)"] --> q{v2 conn claimed<br/>for server?}
    q -- yes --> v2[that conn]
    q -- no --> q2{v1 conn<br/>for node?}
    q2 -- yes --> v1[node-wide conn]
    q2 -- no --> drop[drop / 502]
```

Datagrams *from* a v2 conn are accepted only for its claimed server. `SetServers` closes a claim
when its server leaves the node; `SetNodes` closes every conn of a removed node or changed
fingerprint, as now. The relay still reports tunnel status per node (connected if any conn is up,
traffic summed), so the manager sees no difference.

## Agent update, after the change

```mermaid
sequenceDiagram
    participant P as player
    participant R as relay
    participant RC as relay-client-{id}
    participant E as engine-{id}
    participant A as agent (old to new)
    P->>R: game traffic
    R->>RC: tunnel
    RC->>E: UDP from a stable source address
    Note over A: self-update: helper swaps the agent container
    A--xA: old agent stops
    Note over R,E: data path unaffected
    A->>A: new agent starts, reconciles
    A->>RC: spec hash unchanged, so the container is kept
    A->>RC: reads status.json for the heartbeat
```

The engine keeps seeing the same source address per player, so nobody is kicked. This replaces
step 3 (netns anchor) of [seamless-updates.md](seamless-updates.md). Steps 1 and 2 still matter, now
inside the relay-client: sessions that survive a tunnel reconnect, and a relay that keeps its
session table across restarts.

What still interrupts play:

- a relay update or restart (until seamless-updates step 2);
- a relay-client recreated because its `Revision` changed (only that server's players);
- the one-time migration below.

## Migration of a running node

```mermaid
sequenceDiagram
    participant R as relay (already v2)
    participant Old as old agent (v1 tunnel)
    participant New as new agent
    participant RC as relay-client-{id}
    Old->>R: node-wide v1 conn carries all servers
    Note over Old,New: agent self-update
    Old--xR: v1 conn closes with the old container
    New->>RC: first reconcile creates relay-clients
    RC->>R: v2 conn, claim server
    Note over R: the server's own conn wins from now on
```

Players reconnect once, at that update.

## Trade-offs

- **More containers:** three per server instead of two, each relay-client with its own TLS
  connection and keepalive to the relay. Cheap per server, but it grows linearly.
- **Shared key:** every relay-client holds the node's private tunnel key (read-only). A compromised
  engine-adjacent container still cannot reach it: the key is mounted only into relay-clients,
  which run the project's own code.
- **Staleness:** the agent sees a relay-client only through `status.json`; a status older than 45 s
  counts as disconnected.
- **Two version axes:** the agent image (updated by Admin → Updates) and `relayclient.Revision`
  (decides whether relay-clients are recreated). A change to relay-client code without a
  `Revision` bump reaches a server only when its relay-client is recreated for another reason.
