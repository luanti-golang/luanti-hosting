<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { get_relay, update_relay, rotate_relay_token, disable_relay, enable_relay, delete_relay } from "../../api/relay";
import { format_time, format_ago, format_bytes } from "../../util/format";
import type { ComposeOptions, Node, Relay, RelaySettings, Server } from "../../types";
import RelayState from "../RelayState.vue";
import NodeState from "../NodeState.vue";
import RelayForm from "../RelayForm.vue";
import ComposeFile from "../ComposeFile.vue";
import PageHeader from "../PageHeader.vue";
import ServerState from "../ServerState.vue";
import { set_crumb_label } from "../../service/breadcrumb";
import { get_update_settings } from "../../api/update";
import { update_target } from "../../util/update";
import UpdateStatus from "../UpdateStatus.vue";
import RelayComposeOptions from "../RelayComposeOptions.vue";
import { new_compose_options } from "../../util/compose";

const props = defineProps<{ id: string }>();
const router = useRouter();

const relay = ref<Relay | null>(null);
const nodes = ref<Node[]>([]);
const servers = ref<Server[]>([]);
const edit = ref<RelaySettings | null>(null);
const compose = ref<string | null>(null);
const compose_opts = ref<ComposeOptions>(new_compose_options());
const saved = ref(false);
const global_version = ref("");
const latest_version = ref("");

const node_name = (id: string) => nodes.value.find(n => n.id == id)?.name ?? id;

async function load() {
	const d = await get_relay(props.id);
	if (!d) {
		return;
	}
	relay.value = d.relay;
	set_crumb_label(d.relay.name);
	nodes.value = d.nodes;
	servers.value = d.servers;
	const r = d.relay;
	edit.value = {
		name: r.name, alias: r.alias, port_range_start: r.port_range_start, port_range_end: r.port_range_end,
		tunnel_port: r.tunnel_port, acme_email: "", relay_version_override: r.relay_version_override
	};
}

async function save() {
	if (!edit.value) {
		return;
	}
	relay.value = await update_relay(props.id, edit.value);
	saved.value = true;
}

async function rotate() {
	if (!confirm("Rotate the token? The running relay loses access until it is reinstalled with the new compose file.")) {
		return;
	}
	const r = await rotate_relay_token(props.id, compose_opts.value);
	if (r) {
		relay.value = r.relay;
		compose.value = r.compose;
	}
}

async function toggle_disabled() {
	relay.value = relay.value?.state == "DISABLED" ? await enable_relay(props.id) : await disable_relay(props.id);
}

async function remove() {
	if (!relay.value || !confirm(`Delete relay ${relay.value.name}?`)) {
		return;
	}
	await delete_relay(props.id);
	router.push("/admin/relays");
}

onMounted(async () => {
	const u = await get_update_settings();
	global_version.value = u?.relay_version ?? "";
	latest_version.value = u?.latest_version ?? "";
	await load();
});
</script>

<template>
	<div v-if="relay">
		<PageHeader :title="relay.name" icon="fa-tower-broadcast" :subtitle="relay.alias || undefined">
			<RelayState :state="relay.state"/>
			<template #actions>
				<button class="btn btn-outline-warning" @click="rotate"><i class="fa fa-key"></i> Rotate token</button>
				<button class="btn btn-outline-secondary" @click="toggle_disabled">
					<i class="fa" :class="relay.state == 'DISABLED' ? 'fa-play' : 'fa-pause'"></i>
					{{ relay.state == 'DISABLED' ? "Enable" : "Disable" }}
				</button>
				<button class="btn btn-outline-danger" @click="remove" :disabled="nodes.length > 0"
					:title="nodes.length > 0 ? 'Unassign its nodes first' : ''">
					<i class="fa fa-trash"></i> Delete
				</button>
			</template>
		</PageHeader>
		<ComposeFile v-if="compose" :compose="compose"/>
		<div class="alert alert-warning" v-if="relay.state == 'CREATED' && !compose">
			<i class="fa fa-hourglass-half"></i>
			Waiting for the relay to register. Lost the compose file? Rotate the token to get a new one.
		</div>
		<div class="alert alert-danger" v-if="relay.state == 'OFFLINE' && servers.length > 0">
			<i class="fa fa-triangle-exclamation"></i>
			The relay is offline, so its servers are unreachable. Nothing fails over automatically.
		</div>
		<div class="row g-3">
			<div class="col-lg-6">
				<div class="card h-100">
					<div class="card-header">Details</div>
					<table class="table lh-kv">
						<tbody>
							<tr><th>ID</th><td><code>{{relay.id}}</code></td></tr>
							<tr><th>Address</th><td>{{relay.public_ipv4}} {{relay.public_ipv6}}</td></tr>
							<tr><th>Last seen</th><td>{{format_ago(relay.last_seen)}}</td></tr>
							<tr><th>Version</th><td>{{relay.relay_version || "-"}}</td></tr>
							<tr>
								<th>Image</th>
								<td>
									<code>{{relay.relay_image || "-"}}</code>
									<UpdateStatus class="ms-1" :image="relay.relay_image" :target="update_target(relay.relay_version_override, global_version)"
										:state="relay.update_state" :message="relay.update_message"/>
									<div class="small text-danger" v-if="relay.update_state == 'FAILED'">{{relay.update_message}}</div>
								</td>
							</tr>
							<tr><th>Created</th><td>{{format_time(relay.created)}}</td></tr>
							<tr><th>Routes</th><td>{{servers.length}} / {{relay.port_range_end - relay.port_range_start + 1}}</td></tr>
							<tr>
								<th>Tunnel certificate</th>
								<td><code class="small text-break">{{relay.tunnel_cert_fingerprint || "-"}}</code></td>
							</tr>
							<tr><th>Revision</th><td>{{relay.revision_applied}} applied of {{relay.desired_revision}}</td></tr>
						</tbody>
					</table>
				</div>
			</div>
			<div class="col-lg-6">
				<form @submit.prevent="save" class="card h-100" v-if="edit">
					<div class="card-header">Settings</div>
					<div class="card-body">
						<RelayForm v-model="edit" :create="false" :latest="latest_version"/>
						<hr>
						<p class="form-text mt-0">For the compose file of a new token, only used when rotating it:</p>
						<RelayComposeOptions v-model="compose_opts" :range="[relay.port_range_start, relay.port_range_end]"/>
					</div>
					<div class="card-footer d-flex align-items-center justify-content-end gap-2">
						<span class="text-success" v-if="saved"><i class="fa fa-check"></i> Saved</span>
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
					</div>
				</form>
			</div>
		</div>
		<div class="card mt-3">
			<div class="card-header">Nodes behind this relay</div>
			<div class="table-responsive">
				<table class="table table-hover">
					<thead><tr><th>Name</th><th>State</th><th>Tunnel</th><th>Traffic (in / out)</th></tr></thead>
					<tbody>
						<tr v-for="n in nodes" :key="n.id">
							<td><router-link :to="'/admin/nodes/' + n.id" class="fw-medium">{{n.name}}</router-link></td>
							<td><NodeState :state="n.state"/></td>
							<td>
								<span v-if="n.tunnel_connected" class="text-success">
									<i class="fa fa-link"></i> connected since {{format_time(n.tunnel_since)}}
								</span>
								<span v-else class="text-body-secondary"><i class="fa fa-link-slash"></i> disconnected</span>
							</td>
							<td>{{format_bytes(n.tunnel_rx_bytes)}} / {{format_bytes(n.tunnel_tx_bytes)}}</td>
						</tr>
						<tr v-if="nodes.length == 0">
							<td colspan="4" class="lh-empty">No nodes behind this relay. Pick it when creating a node, or move one on the node's page.</td>
						</tr>
					</tbody>
				</table>
			</div>
		</div>
		<div class="card mt-3">
			<div class="card-header">Routes</div>
			<div class="table-responsive">
				<table class="table table-hover">
					<thead><tr><th>Server</th><th>Node</th><th>Public port</th><th>State</th><th>Route</th></tr></thead>
					<tbody>
						<tr v-for="s in servers" :key="s.id">
							<td><router-link :to="'/servers/' + s.id" class="fw-medium">{{s.name}}</router-link></td>
							<td>{{node_name(s.node_id)}}</td>
							<td>UDP {{s.port}}</td>
							<td><ServerState :state="s.state"/></td>
							<td>
								<span v-if="s.relay_state == 'OK'" class="text-success"><i class="fa fa-check"></i> OK</span>
								<span v-else-if="s.relay_state == 'ERROR'" class="text-danger">
									<i class="fa fa-triangle-exclamation"></i> {{s.relay_message}}
								</span>
								<span v-else class="text-body-secondary">-</span>
							</td>
						</tr>
						<tr v-if="servers.length == 0"><td colspan="5" class="lh-empty">No routes.</td></tr>
					</tbody>
				</table>
			</div>
		</div>
	</div>
</template>
