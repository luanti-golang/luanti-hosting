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
	port_range_start: number;
	port_range_end: number;
	desired_revision: number;
	revision_applied: number;
	created: number;
	// null: players reach the node directly
	relay_id: string | null;
	tunnel_cert_fingerprint: string;
	// tunnel status as last reported by the relay
	tunnel_connected: boolean;
	tunnel_since: number;
	tunnel_rx_bytes: number;
	tunnel_tx_bytes: number;
}

export interface NodeSettings {
	name: string;
	alias: string;
	max_servers: number;
	port_range_start: number;
	port_range_end: number;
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
	port: number;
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
	relay_id: string | null;
	relay_port: number | null;
	relay_state: "" | "OK" | "ERROR"; // route status the relay last reported
	relay_message: string;
}

export interface ServerAddress {
	host: string;
	port: number;
	game_address: string;
	ui_url: string;
	relayed: boolean;
}

export interface ServerView {
	server: Server;
	address: ServerAddress;
	node_name: string;
	// set for servers on a relayed node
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
	http_enabled: boolean;
	desired_revision: number;
	revision_applied: number;
	created: number;
}

export interface RelaySummary extends Relay {
	node_count: number;
	route_count: number;
}

export interface RelaySettings {
	name: string;
	alias: string;
	port_range_start: number;
	port_range_end: number;
	tunnel_port: number;
	http_enabled: boolean;
	acme_email: string; // only used for the compose file, not stored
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
