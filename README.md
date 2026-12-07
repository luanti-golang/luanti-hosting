# luanti-hosting

Manager, agent and relay for hosting Luanti servers on your own docker hosts.
Architecture: [docs/architecture.md](docs/architecture.md).

- `cmd/manager`, `manager/`: web UI, user/admin API, agent API (PostgreSQL)
- `cmd/agent`, `agent/`: runs on each docker node, pulls desired state from the manager and runs
  each server's containers: engine, mtui and a relay-client
- `relayclient/`: the relay-client (`agent relay-client`, same image): one container per server that
  holds the server's tunnel to the relay, configured by the agent through files
- `cmd/relay`, `relay/`: the only public entry point: forwards game traffic (UDP) and mtui (HTTP,
  behind Traefik) through the mutual-TLS tunnels the node's relay-clients open. Every node is
  behind a relay and publishes no ports.
- `agentapi/`: shared REST contracts (manager <-> agent, manager <-> relay)
- `tunnelproto/`: wire format of the node <-> relay tunnel

## Development

```sh
docker compose up                          # postgres + manager on :8080
docker compose --profile relay up relay traefik  # local relay + traefik (needs RELAY_ID/RELAY_TOKEN;
                                                 # create it as "dev", public ports 40000-40009)
docker build -f Dockerfile.agent -t luanti-hosting-agent:dev .  # image for the relay-clients
docker compose --profile agent up agent    # local agent (needs AGENT_ID/AGENT_TOKEN of a node behind "dev")
scripts/e2e-relay.sh up                    # end-to-end check: relay, node, server; own compose project
scripts/e2e-relay.sh down                  # ... and its cleanup
docker compose run --rm integration-test   # tests against postgres
```

The frontend (`manager/public`) is Vue 3 with single-file components and TypeScript, built
by Vite into `manager/public/dist`, which the manager binary embeds:

```sh
cd manager/public
npm ci
npm run build      # type-check (vue-tsc) and build into dist/
npm run lint       # eslint (vue + typescript rules, tabs, double quotes); CI runs it too
npm run lint:fix   # fix what eslint can fix on its own
npm run watch      # rebuild dist/ on every change (the compose `ui` service runs this)
npm run dev        # vite dev server with hot reload on :5173, proxying the API to
                   # MANAGER_URL (default http://localhost:8080)
```

With `WEBDEV=true` the manager serves `dist/` from disk instead of the embedded copy.
