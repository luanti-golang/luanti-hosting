// the manager's JSON types, mirroring manager/types, manager/core and manager/web

export type UserType = "LOCAL" | "GITHUB" | "DISCORD" | "CDB";
export type UserRole = "USER" | "ADMIN";

export interface User {
	id: string;
	name: string;
	type: UserType;
	role: UserRole;
	mail: string;
	created: number;
	lastlogin: number;
}

// payload of the session cookie, from GET api/login
export interface Claims {
	user_id: string;
	name: string;
	role: UserRole;
}

export interface LoginRequest {
	username: string;
	password: string;
}

export interface RegisterRequest {
	name: string;
	password: string;
	captcha_id: string;
	captcha_answer: string;
}

export interface RegisterResponse {
	success: boolean;
	error_invalid_username: boolean;
	error_username_taken: boolean;
	error_password_too_short: boolean;
	error_captcha: boolean;
}

export interface Info {
	baseurl: string;
	version: string;
	github_login: boolean;
	discord_login: boolean;
	cdb_login: boolean;
	default_engine_version: string;
	default_ui_version: string;
	server_create_admin_only: boolean;
}

export interface ErrorResponse {
	success: boolean;
	code: number;
	message: string;
}

export type NodeState = "CREATED" | "ONLINE" | "OFFLINE" | "DISABLED";

export interface Node {
	id: string;
	name: string;
	alias: string;
	state: NodeState;
	registration_expires: number;
	ipv4: string;
	ipv6: string;
	agent_version: string;
	docker_version: string;
	last_seen: number;
	max_servers: number;
	desired_revision: number;
	revision_applied: number;
	created: number;
	// players reach the node's servers only through its relay
	relay_id: string;
	tunnel_cert_fingerprint: string;
	// tunnel status as last reported by the relay
	tunnel_connected: boolean;
	tunnel_since: number;
	tunnel_rx_bytes: number;
	tunnel_tx_bytes: number;
	// automatic updates
	agent_image: string; // the image the agent reported, empty if unknown
	agent_version_override: string; // empty follows the global version
	update_state: UpdateState;
	update_message: string;
}

export interface NodeSettings {
	name: string;
	alias: string;
	max_servers: number;
	relay_id: string; // only used on create; moving goes through assign_node_relay
	agent_version_override?: string; // empty follows the global version
}

export interface NodeDetail {
	node: Node;
	relay: Relay | null;
	servers: Server[];
}

// a fresh registration token's install command, only ever returned once
export interface NodeInstall {
	node: Node;
	install_command: string;
}

// an online node with room, offered in the create-server form
export interface NodeChoice {
	id: string;
	name: string;
	alias: string;
	free: number;
}

export type ServerState = "CREATED" | "PROVISIONING" | "SETUP" | "RUNNING" | "ERROR" | "REMOVING" | "REMOVED";

export interface Server {
	id: string;
	user_id: string;
	node_id: string;
	name: string;
	dns_name: string;
	port: number; // public UDP port on the relay
	engine_version: string;
	ui_version: string;
	admin: string;
	state: ServerState;
	status_message: string;
	created: number;
	purge_data: boolean;
	engine_state: string;
	engine_restarts: number;
	engine_image: string;
	ui_state: string;
	ui_image: string;
	status_updated: number;
	relay_id: string;
	relay_state: "" | "OK" | "ERROR"; // route status the relay last reported
	relay_message: string;
}

export interface ServerAddress {
	host: string;
	port: number;
	game_address: string;
	ui_url: string; // empty without a domain suffix
}

// a single-use link that logs the browser into the server's mtui as its admin
export interface MtuiLogin {
	url: string;
}

export interface ServerView {
	server: Server;
	address: ServerAddress;
	node_name: string;
	relay_name?: string;
	relay_state?: RelayState;
}

export type RelayState = "CREATED" | "ONLINE" | "OFFLINE" | "DISABLED";

export interface Relay {
	id: string;
	name: string;
	alias: string;
	state: RelayState;
	registration_expires: number;
	public_ipv4: string;
	public_ipv6: string;
	relay_version: string;
	last_seen: number;
	tunnel_port: number;
	tunnel_cert_fingerprint: string;
	port_range_start: number;
	port_range_end: number;
	desired_revision: number;
	revision_applied: number;
	created: number;
	// automatic updates
	relay_image: string; // as the relay's updater reported it, empty if unknown
	relay_version_override: string;
	update_state: UpdateState;
	update_message: string;
}

export interface RelaySummary extends Relay {
	node_count: number;
	route_count: number;
}

// options that only go into a generated relay compose file and are not stored
export interface ComposeOptions {
	acme_email: string; // for the bundled Traefik; empty uses the manager's default
	external_traefik?: boolean; // a Traefik already on the relay host instead of the bundled one
	traefik_dynamic_dir?: string; // the directory its file provider watches
	traefik_entrypoint?: string; // empty: websecure
	traefik_certresolver?: string; // empty: no resolver
	// where that Traefik runs; docker puts the relay on its docker network
	traefik_network?: "host" | "bridge" | "docker";
	traefik_docker_network?: string; // that Traefik's docker network, for docker
	published_udp_ports?: string; // e.g. "30000-30019,30100", for docker; empty: the whole port range
}

export interface RelaySettings extends ComposeOptions {
	name: string;
	alias: string;
	port_range_start: number;
	port_range_end: number;
	tunnel_port: number;
	relay_version_override?: string; // empty follows the global version
}

// a self-update the agent or relay reported: running, failed, or none
export type UpdateState = "" | "UPDATING" | "FAILED";

// the versions (image tag or sha256 digest) every agent and relay should run;
// empty turns automatic updates off
export interface UpdateSettings {
	agent_version: string;
	relay_version: string;
	// the repositories new installs use; installed ones keep their own
	agent_repository: string;
	relay_repository: string;
	// the manager's own version, offered as the latest; empty for a dev build
	latest_version: string;
}

export interface RelayDetail {
	relay: Relay;
	nodes: Node[];
	servers: Server[];
}

// a fresh registration token's compose file, only ever returned once
export interface RelayInstall {
	relay: Relay;
	compose: string;
}

export interface ServerCreate {
	name: string;
	dns_name: string;
	node_id: string; // empty: the manager picks one
	engine_version: string;
	ui_version: string;
	admin: string; // defaults to the user's name
}

export interface ServerUpdate {
	name: string;
	engine_version: string;
	ui_version: string;
}
