# luanti-hosting

Manager + agent for hosting Luanti servers on your own docker hosts.
The architecture plan and implementation progress: [plans/luanti-hosting-architecture.md](plans/luanti-hosting-architecture.md).

- `cmd/manager`, `manager/`: web UI, user/admin API, agent API (PostgreSQL)
- `cmd/agent`, `agent/`: runs on each docker node, pulls desired state from the manager
- `agentapi/`: shared REST contract between both

## Development

```sh
docker compose up                          # postgres + manager on :8080
docker compose --profile agent up agent    # local agent (needs AGENT_ID/AGENT_TOKEN)
docker compose run --rm integration-test   # tests against postgres
```

The frontend (`manager/public`, Vue 3 without a build step for development) needs its
libraries installed once: `cd manager/public && npm ci` (the compose `ui` service does this).
With `WEBDEV=true` the manager serves it straight from disk.
