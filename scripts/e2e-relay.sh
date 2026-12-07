#!/usr/bin/env bash
# End-to-end check of a node behind a relay in the dev compose environment
# (docs/architecture.md, "Testing"). Runs as its own compose project, so
# the normal dev database, volumes and agent data dir stay untouched.
#
#   scripts/e2e-relay.sh up      start everything, set up relay, node and server, then check
#   scripts/e2e-relay.sh check   only the checks (after up)
#   scripts/e2e-relay.sh down    delete the server, stop and remove the project and its data
#
# The chain under test:
#   player --udp--> localhost:4000x (relay) --tunnel--> relay-client-* --> engine-*:4000x (luanti network)
#   curl --https--> localhost:8443 (traefik) --> relay :7480 --tunnel--> relay-client-* --> mtui-*:8080
# Nothing is published on the docker host for the server itself. The agent
# only manages the containers: restarting it does not interrupt game traffic.
#
# Needs docker compose, curl, jq and python3 with bcrypt. The engine starts once
# mtui has provisioned minetest_game (git clone), so the first run takes a while.
set -euo pipefail
cd "$(dirname "$0")/.."

PROJECT=luanti-hosting-e2e
export SERVER_DOMAIN_SUFFIX=.luanti.local
export AGENT_DATA_DIR=/tmp/luanti-hosting-e2e-data
STATE=/tmp/luanti-hosting-e2e.env # ids and tokens between the subcommands
JAR=/tmp/luanti-hosting-e2e.cookies
MANAGER=http://localhost:8080
ADMIN_PASSWORD=admin-e2e
FQDN=world$SERVER_DOMAIN_SUFFIX
# the agent runs from source; its relay-clients need a real agent image
export RELAY_CLIENT_IMAGE=luanti-hosting-agent:e2e

compose() { docker compose -p "$PROJECT" --profile relay --profile agent "$@"; }
log() { printf '\033[1m== %s\033[0m\n' "$*"; }
fail() { printf '\033[31mFAIL: %s\033[0m\n' "$*" >&2; exit 1; }

# wait_for <seconds> <description> <command...>: retries the command every 2s
wait_for() {
	local timeout=$1 what=$2
	shift 2
	local end=$((SECONDS + timeout))
	until "$@" >/dev/null 2>&1; do
		((SECONDS < end)) || fail "timed out waiting for $what"
		sleep 2
	done
}

# api <method> <path> [json body]
api() {
	local args=(-sS -f -b "$JAR" -c "$JAR" -X "$1" "$MANAGER$2")
	[[ $# -ge 3 ]] && args+=(-H 'Content-Type: application/json' -d "$3")
	curl "${args[@]}"
}

manager_up() { [[ $(curl -s -o /dev/null -w '%{http_code}' "$MANAGER/api/login") == 401 ]]; }

seed_admin() {
	local hash
	hash=$(python3 -c "import bcrypt; print(bcrypt.hashpw(b'$ADMIN_PASSWORD', bcrypt.gensalt()).decode())")
	# ADMIN_USERS=admin in the compose file promotes the user at login
	compose exec -T postgres psql -q -U postgres -v ON_ERROR_STOP=1 -v hash="$hash" <<-'SQL'
		insert into public.user(id, name, hash, type, created)
		values (gen_random_uuid()::text, 'admin', :'hash', 'LOCAL', extract(epoch from now())::bigint)
		on conflict (name) do update set hash = excluded.hash;
	SQL
}

up() {
	log "starting postgres and the manager (first start compiles, give it a few minutes)"
	compose up -d postgres manager
	wait_for 600 "the manager" manager_up
	seed_admin
	api POST /api/login "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" >/dev/null

	log "relay 'dev': public ports 40000-40009, tunnel 7400, HTTP routing"
	local relay_id install
	relay_id=$(api GET /api/admin/relays | jq -r '.[] | select(.name=="dev") | .id')
	if [[ -n $relay_id ]]; then
		install=$(api POST "/api/admin/relays/$relay_id/rotate-token" '{"acme_email":"dev@example.org"}')
	else
		install=$(api POST /api/admin/relays '{"name":"dev","port_range_start":40000,"port_range_end":40009,"tunnel_port":7400,"acme_email":"dev@example.org"}')
	fi
	RELAY_ID=$(jq -r .relay.id <<<"$install")
	RELAY_TOKEN=$(jq -r .compose <<<"$install" | sed -n 's/.*RELAY_TOKEN: "\(.*\)"/\1/p')

	log "node 'local' behind the relay, on this docker host"
	local node_id
	node_id=$(api GET /api/admin/nodes | jq -r '.[] | select(.name=="local") | .id')
	if [[ -n $node_id ]]; then
		install=$(api POST "/api/admin/nodes/$node_id/rotate-token")
	else
		install=$(api POST /api/admin/nodes "{\"name\":\"local\",\"max_servers\":5,\"relay_id\":\"$RELAY_ID\"}")
	fi
	AGENT_ID=$(jq -r .node.id <<<"$install")
	AGENT_TOKEN=$(jq -r .install_command <<<"$install" | sed -n 's/.*AGENT_TOKEN=\([0-9a-f]*\).*/\1/p')
	[[ -n $RELAY_TOKEN && -n $AGENT_TOKEN ]] || fail "no registration tokens in the install answers"

	log "building the agent image for the relay-clients ($RELAY_CLIENT_IMAGE)"
	docker build -q -f Dockerfile.agent -t "$RELAY_CLIENT_IMAGE" . >/dev/null

	log "starting relay, traefik and agent"
	# the relay-clients run on the agent's network and reach the relay's
	# published tunnel port through its gateway
	docker network inspect luanti >/dev/null 2>&1 || docker network create --label luanti-hosting.managed=true luanti >/dev/null
	RELAY_PUBLIC_IPV4=$(docker network inspect luanti -f '{{range .IPAM.Config}}{{.Gateway}} {{end}}' | tr ' ' '\n' | grep -m1 '\.')
	[[ -n $RELAY_PUBLIC_IPV4 ]] || fail "no IPv4 gateway on the luanti network"
	export RELAY_ID RELAY_TOKEN AGENT_ID AGENT_TOKEN RELAY_PUBLIC_IPV4
	compose up -d relay traefik agent

	log "waiting for relay and agent to register (servers need both)"
	wait_for 600 "the relay to come online" relay_online
	wait_for 600 "the node to come online" node_online

	log "server 'world' on the node"
	SERVER_ID=$(api GET /api/servers | jq -r '.[] | select(.server.dns_name=="world") | .server.id')
	if [[ -z $SERVER_ID ]]; then
		SERVER_ID=$(api POST /api/servers "{\"name\":\"e2e world\",\"dns_name\":\"world\",\"node_id\":\"$AGENT_ID\"}" | jq -r .server.id)
	fi
	printf 'RELAY_ID=%s\nAGENT_ID=%s\nSERVER_ID=%s\n' "$RELAY_ID" "$AGENT_ID" "$SERVER_ID" >"$STATE"

	check
}

relay_online() { [[ $(api GET "/api/admin/relays/$RELAY_ID" | jq -r .relay.state) == ONLINE ]]; }
node_online() { [[ $(api GET "/api/admin/nodes/$AGENT_ID" | jq -r .node.state) == ONLINE ]]; }
node_tunnel_connected() { [[ $(api GET "/api/admin/nodes/$AGENT_ID" | jq -r .node.tunnel_connected) == true ]]; }
server_running() { [[ $(api GET "/api/servers/$SERVER_ID" | jq -r .server.state) == RUNNING ]]; }
route_ok() { [[ $(api GET "/api/servers/$SERVER_ID" | jq -r .server.relay_state) == OK ]]; }

# probe <port>: a Luanti client handshake, see scripts/luanti-probe.py
probe() { python3 scripts/luanti-probe.py "$1"; }
# probe_session <port> <command...>: the session is still accepted after the command ran
probe_session() {
	local port=$1
	shift
	python3 scripts/luanti-probe.py --session "$port" -- "$@"
}

mtui_via_traefik() {
	local code
	code=$(curl -sk -o /dev/null -w '%{http_code}' --resolve "$FQDN:8443:127.0.0.1" "https://$FQDN:8443/")
	[[ $code == 200 ]]
}

check() {
	# shellcheck disable=SC1090
	source "$STATE"
	api POST /api/login "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" >/dev/null

	log "waiting for the tunnel (relay-client -> relay)"
	wait_for 600 "the node's tunnel" node_tunnel_connected
	log "waiting for the relay's route"
	wait_for 120 "the relay route" route_ok
	log "waiting for the engine (mtui provisions minetest_game first)"
	wait_for 900 "the server to run" server_running

	local view relay_port
	view=$(api GET "/api/servers/$SERVER_ID")
	relay_port=$(jq -r .server.port <<<"$view")
	echo "server: $(jq -c '{state: .server.state, port: .server.port, address: .address}' <<<"$view")"

	log "game traffic: a Luanti client handshake via localhost:$relay_port (relay)"
	wait_for 60 "an answer from the engine through the relay" probe "$relay_port"
	probe "$relay_port"

	log "mtui via traefik: https://$FQDN:8443/"
	wait_for 60 "mtui through traefik" mtui_via_traefik
	curl -sk --resolve "$FQDN:8443:127.0.0.1" "https://$FQDN:8443/" | grep -o '<title>[^<]*</title>' || true
	echo "the plain http entrypoint redirects: $(curl -s -o /dev/null -w '%{http_code} -> %{redirect_url}' -H "Host: $FQDN" http://localhost:8000/)"
	echo "an unknown host gets no route: $(curl -sk -o /dev/null -w '%{http_code}' --resolve "nope$SERVER_DOMAIN_SUFFIX:8443:127.0.0.1" "https://nope$SERVER_DOMAIN_SUFFIX:8443/")"

	local tunnel
	tunnel=$(api GET "/api/admin/nodes/$AGENT_ID" | jq -c '.node | {tunnel_connected, tunnel_rx_bytes, tunnel_tx_bytes}')
	echo "tunnel: $tunnel"

	local rc
	rc=$(docker ps --filter "label=luanti-hosting.server-id=$SERVER_ID" --filter label=luanti-hosting.role=relay-client --format '{{.Names}} {{.Status}}')
	[[ -n $rc ]] || fail "no relay-client container for the server"
	echo "relay-client: $rc"

	log "agent restart during a game session: the session survives"
	probe_session "$relay_port" docker restart "$(compose ps -q agent)"
	wait_for 120 "the node to come back online" node_online

	log "all checks passed"
	echo "join with a real client:  luanti --address 127.0.0.1 --port $relay_port --name e2e --password e2e --go"
	echo "mtui in a browser:        add '127.0.0.1 $FQDN' to /etc/hosts, open https://$FQDN:8443/"
	echo "tear down:                scripts/e2e-relay.sh down"
}

server_gone() { [[ $(curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$MANAGER/api/servers/$SERVER_ID") == 404 ]]; }

down() {
	if [[ -f $STATE ]] && manager_up; then
		# shellcheck disable=SC1090
		source "$STATE"
		api POST /api/login "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\"}" >/dev/null || true
		if ! server_gone; then
			log "deleting the server (the agent removes its containers)"
			api DELETE "/api/servers/$SERVER_ID?purge=true" >/dev/null || true
			wait_for 120 "the server's removal" server_gone || true
		fi
	fi
	log "removing the compose project and its volumes"
	compose down -v --remove-orphans
	# the world files belong to the engine's uid
	docker run --rm -v /tmp:/tmp alpine rm -rf "$AGENT_DATA_DIR"
	rm -f "$STATE" "$JAR"
}

case "${1:-}" in
up) up ;;
check) check ;;
down) down ;;
*)
	echo "usage: $0 up|check|down" >&2
	exit 2
	;;
esac
