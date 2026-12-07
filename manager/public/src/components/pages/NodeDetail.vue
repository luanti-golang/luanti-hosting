<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { get_node, update_node, rotate_node_token, disable_node, enable_node, delete_node, assign_node_relay } from "../../api/node";
import { get_relays } from "../../api/relay";
import { get_update_settings } from "../../api/update";
import { update_target } from "../../util/update";
import UpdateStatus from "../UpdateStatus.vue";
import { format_time, format_ago, format_bytes } from "../../util/format";
import type { Node, NodeSettings, Relay, RelaySummary, Server } from "../../types";
import RelayState from "../RelayState.vue";
import NodeState from "../NodeState.vue";
import NodeForm from "../NodeForm.vue";
import InstallCommand from "../InstallCommand.vue";
import PageHeader from "../PageHeader.vue";
import ServerState from "../ServerState.vue";
import { set_crumb_label } from "../../service/breadcrumb";

const props = defineProps<{ id: string }>();
const router = useRouter();

const node = ref<Node | null>(null);
const relay = ref<Relay | null>(null);
const relays = ref<RelaySummary[]>([]);
const relay_choice = ref("");
const servers = ref<Server[]>([]);
const edit = ref<NodeSettings | null>(null);
const install_command = ref<string | null>(null);
const saved = ref(false);
const global_version = ref("");
const latest_version = ref("");

async function load() {
	const d = await get_node(props.id);
	if (!d) {
		return;
	}
	node.value = d.node;
	relay.value = d.relay;
	relay_choice.value = d.node.relay_id;
	set_crumb_label(d.node.name);
	servers.value = d.servers;
	edit.value = {
		name: d.node.name, alias: d.node.alias, max_servers: d.node.max_servers, relay_id: d.node.relay_id,
		agent_version_override: d.node.agent_version_override
	};
}

async function assign() {
	const current = node.value?.relay_id ?? "";
	const target = relays.value.find(r => r.id == relay_choice.value);
	if (!node.value || !target || relay_choice.value == current) {
		return;
	}
	const n = servers.value.length;
	if (!confirm(`Move node ${node.value.name} behind relay ${target.name}?\n\n` +
		`Its ${n} server(s) get a new address (the relay's IP and a new port) and their engines restart: ` +
		"connected players are dropped and saved server addresses stop working.")) {
		relay_choice.value = current;
		return;
	}
	try {
		node.value = await assign_node_relay(props.id, relay_choice.value);
	} catch {
		relay_choice.value = current;
		return;
	}
	await load();
}

async function save() {
	if (!edit.value) {
		return;
	}
	node.value = await update_node(props.id, edit.value);
	saved.value = true;
}

async function rotate() {
	if (!confirm("Rotate the token? The running agent loses access until it is reinstalled with the new command.")) {
		return;
	}
	const r = await rotate_node_token(props.id);
	if (r) {
		node.value = r.node;
		install_command.value = r.install_command;
	}
}

async function toggle_disabled() {
	node.value = node.value?.state == "DISABLED" ? await enable_node(props.id) : await disable_node(props.id);
}

async function remove() {
	if (!node.value || !confirm(`Delete node ${node.value.name}?`)) {
		return;
	}
	await delete_node(props.id);
	router.push("/admin/nodes");
}

onMounted(async () => {
	relays.value = await get_relays() ?? [];
	const u = await get_update_settings();
	global_version.value = u?.agent_version ?? "";
	latest_version.value = u?.latest_version ?? "";
	await load();
});
</script>

<template>
	<div v-if="node">
		<PageHeader :title="node.name" icon="fa-server" :subtitle="node.alias || undefined">
			<NodeState :state="node.state"/>
			<template #actions>
				<button class="btn btn-outline-warning" @click="rotate"><i class="fa fa-key"></i> Rotate token</button>
				<button class="btn btn-outline-secondary" @click="toggle_disabled">
					<i class="fa" :class="node.state == 'DISABLED' ? 'fa-play' : 'fa-pause'"></i>
					{{ node.state == 'DISABLED' ? "Enable" : "Disable" }}
				</button>
				<button class="btn btn-outline-danger" @click="remove" :disabled="servers.length > 0"
					:title="servers.length > 0 ? 'Remove its servers first' : ''">
					<i class="fa fa-trash"></i> Delete
				</button>
			</template>
		</PageHeader>
		<InstallCommand v-if="install_command" :command="install_command"/>
		<div class="alert alert-warning" v-if="node.state == 'CREATED' && !install_command">
			<i class="fa fa-hourglass-half"></i>
			Waiting for the agent to register. Lost the install command? Rotate the token to get a new one.
		</div>
		<div class="row g-3">
			<div class="col-lg-6">
				<div class="card h-100">
					<div class="card-header">Details</div>
					<table class="table lh-kv">
						<tbody>
							<tr><th>ID</th><td><code>{{node.id}}</code></td></tr>
							<tr><th>Address</th><td>{{node.ipv4}} {{node.ipv6}}</td></tr>
							<tr><th>Last seen</th><td>{{format_ago(node.last_seen)}}</td></tr>
							<tr><th>Agent / Docker</th><td>{{node.agent_version || "-"}} / {{node.docker_version || "-"}}</td></tr>
							<tr>
								<th>Agent image</th>
								<td>
									<code>{{node.agent_image || "-"}}</code>
									<UpdateStatus class="ms-1" :image="node.agent_image" :target="update_target(node.agent_version_override, global_version)"
										:state="node.update_state" :message="node.update_message"/>
									<div class="small text-danger" v-if="node.update_state == 'FAILED'">{{node.update_message}}</div>
								</td>
							</tr>
							<tr><th>Created</th><td>{{format_time(node.created)}}</td></tr>
							<tr><th>Servers</th><td>{{servers.length}} / {{node.max_servers}}</td></tr>
							<tr><th>Revision</th><td>{{node.revision_applied}} applied of {{node.desired_revision}}</td></tr>
						</tbody>
					</table>
				</div>
			</div>
			<div class="col-lg-6">
				<form @submit.prevent="save" class="card h-100" v-if="edit">
					<div class="card-header">Settings</div>
					<div class="card-body">
						<NodeForm v-model="edit" :create="false" :latest="latest_version"/>
					</div>
					<div class="card-footer d-flex align-items-center justify-content-end gap-2">
						<span class="text-success" v-if="saved"><i class="fa fa-check"></i> Saved</span>
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
					</div>
				</form>
			</div>
		</div>
		<div class="card mt-3">
			<div class="card-header">Relay</div>
			<div class="card-body">
				<p class="small text-body-secondary mb-3">
					Players reach the node's servers only through its relay: the relay has the public address and
					forwards the game and mtui traffic through the tunnels the node opens, one per server (its
					relay-client). The node itself publishes no ports; the tunnel shows connected while any is up.
				</p>
				<div class="row g-2 align-items-end">
					<div class="col-md-6">
						<label class="form-label">Relay</label>
						<select class="form-select" v-model="relay_choice">
							<option v-for="r in relays" :key="r.id" :value="r.id" :disabled="r.state == 'DISABLED' && r.id != node.relay_id">
								{{r.name}} ({{r.state}}, {{r.route_count}} / {{r.port_range_end - r.port_range_start + 1}} ports used)
							</option>
						</select>
					</div>
					<div class="col-md-3">
						<button class="btn btn-primary" @click="assign" :disabled="relay_choice == node.relay_id">
							<i class="fa fa-tower-broadcast"></i> Move
						</button>
					</div>
				</div>
				<table class="table lh-kv mt-3 mb-0" v-if="relay">
					<tbody>
						<tr>
							<th>Relay</th>
							<td>
								<router-link :to="'/admin/relays/' + relay.id" class="fw-medium">{{relay.name}}</router-link>
								<RelayState class="ms-1" :state="relay.state"/>
							</td>
						</tr>
						<tr>
							<th>Tunnel</th>
							<td>
								<span v-if="node.tunnel_connected" class="text-success">
									<i class="fa fa-link"></i> connected since {{format_time(node.tunnel_since)}}
								</span>
								<span v-else class="text-body-secondary"><i class="fa fa-link-slash"></i> disconnected</span>
							</td>
						</tr>
						<tr><th>Traffic (in / out)</th><td>{{format_bytes(node.tunnel_rx_bytes)}} / {{format_bytes(node.tunnel_tx_bytes)}}</td></tr>
					</tbody>
				</table>
			</div>
		</div>
		<div class="card mt-3">
			<div class="card-header">Servers on this node</div>
			<div class="table-responsive">
				<table class="table table-hover">
					<thead><tr><th>Name</th><th>Public port</th><th>State</th></tr></thead>
					<tbody>
						<tr v-for="s in servers" :key="s.id">
							<td><router-link :to="'/servers/' + s.id" class="fw-medium">{{s.name}}</router-link></td>
							<td>UDP {{s.port}}</td>
							<td><ServerState :state="s.state"/></td>
						</tr>
						<tr v-if="servers.length == 0"><td colspan="3" class="lh-empty">No servers on this node.</td></tr>
					</tbody>
				</table>
			</div>
		</div>
	</div>
</template>
