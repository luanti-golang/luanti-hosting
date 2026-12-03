<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";
import { get_server, update_server, delete_server, forget_server } from "../../api/server";
import { has_role } from "../../service/login";
import { format_time, format_ago } from "../../util/format";
import type { ServerUpdate, ServerView } from "../../types";
import ServerState from "../ServerState.vue";

const props = defineProps<{ id: string }>();
const router = useRouter();

const view = ref<ServerView | null>(null);
const edit = ref<ServerUpdate | null>(null);
const saved = ref(false);
const purge = ref(false);
let timer: number | undefined;

const server = computed(() => view.value?.server);
const removing = computed(() => server.value?.state == "REMOVING");

async function load() {
	view.value = await get_server(props.id);
	const s = view.value?.server;
	if (s) {
		edit.value = { name: s.name, engine_version: s.engine_version, ui_version: s.ui_version };
	}
}

async function refresh() {
	try {
		view.value = await get_server(props.id);
	} catch {
		// gone after the removal finished
		clearInterval(timer);
		router.push("/servers");
	}
}

async function save() {
	if (!edit.value || !server.value) {
		return;
	}
	if (edit.value.engine_version != server.value.engine_version &&
		!confirm("Changing the engine version restarts the server. Continue?")) {
		return;
	}
	view.value = await update_server(props.id, edit.value);
	saved.value = true;
}

async function remove() {
	if (!server.value) {
		return;
	}
	const what = purge.value ? "and delete its world for good" : "(the world is kept in the node's trash)";
	if (!confirm(`Remove server ${server.value.name} ${what}?`)) {
		return;
	}
	view.value = await delete_server(props.id, purge.value);
}

async function forget() {
	if (!confirm("Forget this server without waiting for its node? Anything still running there stays.")) {
		return;
	}
	clearInterval(timer);
	await forget_server(props.id);
	router.push("/admin/servers");
}

onMounted(() => {
	load();
	// state changes arrive with the agent's status reports
	timer = window.setInterval(refresh, 5000);
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
	<div v-if="view && server">
		<h4>
			<i class="fa fa-cubes"></i> {{server.name}}
			<ServerState :state="server.state"/>
		</h4>
		<div class="alert alert-warning" v-if="server.state == 'SETUP'">
			Install a game in mtui to start the server.
		</div>
		<div class="alert alert-info" v-if="removing">
			Removing: waiting for the node to remove the containers.
		</div>
		<div class="alert alert-danger" v-if="server.state == 'ERROR'">{{server.status_message}}</div>
		<div class="row">
			<div class="col-md-6">
				<table class="table">
					<tbody>
						<tr>
							<th>Game address</th>
							<td>
								<code v-if="view.address.game_address">{{view.address.game_address}}</code>
								<span class="text-muted" v-else>known once the node has registered</span>
							</td>
						</tr>
						<tr>
							<th>mtui</th>
							<td>
								<a :href="view.address.ui_url" target="_blank" v-if="view.address.ui_url">{{view.address.ui_url}}</a>
								<span v-else>-</span>
							</td>
						</tr>
						<tr><th>Status</th><td>{{server.status_message || "-"}}</td></tr>
						<tr>
							<th>Engine</th>
							<td>
								{{server.engine_state || "-"}}
								<span v-if="server.engine_restarts" class="text-warning">({{server.engine_restarts}} restarts)</span>
								<div class="text-muted small">{{server.engine_image}}</div>
							</td>
						</tr>
						<tr>
							<th>mtui container</th>
							<td>{{server.ui_state || "-"}} <div class="text-muted small">{{server.ui_image}}</div></td>
						</tr>
						<tr><th>Last report</th><td>{{format_ago(server.status_updated)}}</td></tr>
						<tr><th>Node</th><td>{{view.node_name}}</td></tr>
						<tr><th>In-game admin</th><td>{{server.admin}}</td></tr>
						<tr><th>Created</th><td>{{format_time(server.created)}}</td></tr>
					</tbody>
				</table>
			</div>
			<div class="col-md-6">
				<form @submit.prevent="save" class="card p-3 mb-3" v-if="edit">
					<h5>Settings</h5>
					<fieldset :disabled="removing">
						<label class="form-label">Name</label>
						<input class="form-control mb-2" v-model="edit.name" required maxlength="64">
						<label class="form-label">Engine version</label>
						<input class="form-control mb-2" v-model="edit.engine_version" required>
						<label class="form-label">mtui version</label>
						<input class="form-control mb-2" v-model="edit.ui_version" required>
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
						<span class="text-success ms-2" v-if="saved"><i class="fa fa-check"></i> Saved</span>
					</fieldset>
				</form>
				<div class="card p-3 border-danger" v-if="!removing">
					<h5>Remove</h5>
					<div class="form-check mb-2">
						<input class="form-check-input" type="checkbox" id="purge" v-model="purge">
						<label class="form-check-label" for="purge">Also delete the world</label>
					</div>
					<div>
						<button class="btn btn-danger" @click="remove"><i class="fa fa-trash"></i> Remove server</button>
					</div>
				</div>
				<div class="card p-3 border-warning" v-if="removing && has_role('ADMIN')">
					<h5>Node gone?</h5>
					<p class="small">Forget the server without waiting for its node.</p>
					<div><button class="btn btn-warning" @click="forget"><i class="fa fa-eraser"></i> Forget</button></div>
				</div>
			</div>
		</div>
	</div>
</template>
