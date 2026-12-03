<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { get_node, update_node, rotate_node_token, disable_node, enable_node, delete_node } from "../../api/node";
import { format_time, format_ago } from "../../util/format";
import type { Node, Server } from "../../types";
import NodeState from "../NodeState.vue";
import NodeForm from "../NodeForm.vue";
import InstallCommand from "../InstallCommand.vue";

const props = defineProps<{ id: string }>();
const router = useRouter();

const node = ref<Node | null>(null);
const servers = ref<Server[]>([]);
const edit = ref<Node | null>(null);
const install_command = ref<string | null>(null);
const saved = ref(false);

async function load() {
	const d = await get_node(props.id);
	if (!d) {
		return;
	}
	node.value = d.node;
	servers.value = d.servers;
	edit.value = { ...d.node };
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

onMounted(load);
</script>

<template>
	<div v-if="node">
		<h4>
			<i class="fa fa-server"></i> {{node.name}}
			<NodeState :state="node.state"/>
		</h4>
		<InstallCommand v-if="install_command" :command="install_command"/>
		<div class="alert alert-warning" v-if="node.state == 'CREATED' && !install_command">
			Waiting for the agent to register. Lost the install command? Rotate the token to get a new one.
		</div>
		<div class="row">
			<div class="col-md-6">
				<table class="table">
					<tbody>
						<tr><th>ID</th><td><code>{{node.id}}</code></td></tr>
						<tr><th>Address</th><td>{{node.ipv4}} {{node.ipv6}}</td></tr>
						<tr><th>Last seen</th><td>{{format_ago(node.last_seen)}}</td></tr>
						<tr><th>Agent / Docker</th><td>{{node.agent_version || "-"}} / {{node.docker_version || "-"}}</td></tr>
						<tr><th>Created</th><td>{{format_time(node.created)}}</td></tr>
						<tr><th>Servers</th><td>{{servers.length}} / {{node.max_servers}}</td></tr>
						<tr><th>Revision</th><td>{{node.revision_applied}} applied of {{node.desired_revision}}</td></tr>
					</tbody>
				</table>
				<div class="d-flex gap-2">
					<button class="btn btn-warning" @click="rotate"><i class="fa fa-key"></i> Rotate token</button>
					<button class="btn btn-secondary" @click="toggle_disabled">
						<i class="fa" :class="node.state == 'DISABLED' ? 'fa-play' : 'fa-pause'"></i>
						{{ node.state == 'DISABLED' ? "Enable" : "Disable" }}
					</button>
					<button class="btn btn-danger" @click="remove" :disabled="servers.length > 0"
						:title="servers.length > 0 ? 'Remove its servers first' : ''">
						<i class="fa fa-trash"></i> Delete
					</button>
				</div>
			</div>
			<div class="col-md-6">
				<form @submit.prevent="save" class="card p-3" v-if="edit">
					<h5>Settings</h5>
					<NodeForm v-model="edit" :create="false"/>
					<div class="mt-3">
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
						<span class="text-success ms-2" v-if="saved"><i class="fa fa-check"></i> Saved</span>
					</div>
				</form>
			</div>
		</div>
		<h5 class="mt-4">Servers</h5>
		<table class="table table-sm">
			<thead><tr><th>Name</th><th>Port</th><th>State</th></tr></thead>
			<tbody>
				<tr v-for="s in servers" :key="s.id"><td><router-link :to="'/servers/' + s.id">{{s.name}}</router-link></td><td>{{s.port}}</td><td>{{s.state}}</td></tr>
				<tr v-if="servers.length == 0"><td colspan="3" class="text-muted">No servers on this node.</td></tr>
			</tbody>
		</table>
	</div>
</template>
