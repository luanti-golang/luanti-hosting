<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { get_server, update_server, delete_server, forget_server, mtui_login } from "../../api/server";
import { has_role } from "../../service/login";
import { format_time, format_ago } from "../../util/format";
import type { ServerUpdate, ServerView } from "../../types";
import ServerState from "../ServerState.vue";
import PageHeader from "../PageHeader.vue";
import { set_crumb_label } from "../../service/breadcrumb";

const props = defineProps<{ id: string }>();
const router = useRouter();

const view = ref<ServerView | null>(null);
const edit = ref<ServerUpdate | null>(null);
const saved = ref(false);
const purge = ref(false);
let timer: number | undefined;

const server = computed(() => view.value?.server);
const removing = computed(() => server.value?.state == "REMOVING");
const copied = ref(false);

watch(() => server.value?.name, name => name && set_crumb_label(name));

async function copy_address() {
	if (view.value?.address.game_address) {
		await navigator.clipboard.writeText(view.value.address.game_address);
		copied.value = true;
	}
}

// opens mtui logged in as the server's admin. The tab opens right away, while
// the click still counts as one, so popup blockers let it through.
async function open_mtui_admin() {
	const win = window.open("", "_blank");
	try {
		const login = await mtui_login(props.id);
		if (win && login) {
			win.opener = null;
			win.location.href = login.url;
			return;
		}
	} catch {
		// shown in the error toast
	}
	win?.close();
}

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
		<PageHeader :title="server.name" icon="fa-cubes" :subtitle="'on ' + view.node_name">
			<ServerState :state="server.state"/>
			<template #actions>
				<button class="btn btn-primary" @click="open_mtui_admin" v-if="view.address.ui_url && !removing"
					:title="'Log into mtui as ' + server.admin">
					<i class="fa fa-arrow-up-right-from-square"></i> Open mtui as admin
				</button>
			</template>
		</PageHeader>
		<div class="alert alert-warning" v-if="server.state == 'SETUP'">
			<i class="fa fa-gamepad"></i> Install a game in mtui to start the server.
		</div>
		<div class="alert alert-info" v-if="removing">
			<i class="fa fa-spinner fa-spin"></i> Removing: waiting for the node to remove the containers.
		</div>
		<div class="alert alert-danger" v-if="view.relay_state == 'OFFLINE'">
			<i class="fa fa-tower-broadcast"></i> The relay {{view.relay_name}} is offline: the server cannot be reached until it is back.
		</div>
		<div class="alert alert-danger" v-if="server.relay_state == 'ERROR'">
			<i class="fa fa-tower-broadcast"></i> The relay cannot forward this server: {{server.relay_message}}
		</div>
		<div class="alert alert-danger" v-if="server.state == 'ERROR'">
			<i class="fa fa-triangle-exclamation"></i> {{server.status_message}}
		</div>
		<div class="row g-3">
			<div class="col-lg-7">
				<div class="card">
					<div class="card-header">Connection</div>
					<div class="card-body">
						<div class="text-body-secondary small mb-1">Game address</div>
						<div class="d-flex align-items-center gap-2" v-if="view.address.game_address">
							<code class="fs-5">{{view.address.game_address}}</code>
							<button class="btn btn-sm btn-outline-secondary" @click="copy_address" title="Copy">
								<i class="fa" :class="copied ? 'fa-check' : 'fa-copy'"></i>
							</button>
						</div>
						<span class="text-body-secondary" v-else>known once the relay has registered</span>
						<div class="text-body-secondary small mt-3 mb-1">mtui</div>
						<a :href="view.address.ui_url" target="_blank" rel="noopener" v-if="view.address.ui_url">{{view.address.ui_url}}</a>
						<span class="text-body-secondary" v-else>- (needs a domain name)</span>
					</div>
				</div>
				<div class="card mt-3">
					<div class="card-header">Status</div>
					<table class="table lh-kv">
						<tbody>
							<tr><th>Status</th><td>{{server.status_message || "-"}}</td></tr>
							<tr>
								<th>Engine</th>
								<td>
									{{server.engine_state || "-"}}
									<span v-if="server.engine_restarts" class="text-warning">({{server.engine_restarts}} restarts)</span>
									<div class="text-body-secondary small">{{server.engine_image}}</div>
								</td>
							</tr>
							<tr>
								<th>mtui container</th>
								<td>{{server.ui_state || "-"}} <div class="text-body-secondary small">{{server.ui_image}}</div></td>
							</tr>
							<tr><th>Last report</th><td>{{format_ago(server.status_updated)}}</td></tr>
							<tr><th>Node</th><td>{{view.node_name}}</td></tr>
							<tr v-if="view.relay_name">
								<th>Relay</th>
								<td>
									{{view.relay_name}} <span class="text-body-secondary">({{view.relay_state}})</span>
									<div class="text-body-secondary small">
										Players connect through the relay on UDP port {{server.port}}.
									</div>
								</td>
							</tr>
							<tr>
								<th>Admin</th>
								<td>
									{{server.admin}}
									<div class="text-body-secondary small">
										In the game and in mtui. "Open mtui as admin" logs you in; set a password in mtui to log in elsewhere.
									</div>
								</td>
							</tr>
							<tr><th>Created</th><td>{{format_time(server.created)}}</td></tr>
						</tbody>
					</table>
				</div>
			</div>
			<div class="col-lg-5">
				<form @submit.prevent="save" class="card" v-if="edit">
					<div class="card-header">Settings</div>
					<fieldset :disabled="removing">
						<div class="card-body">
							<label class="form-label">Name</label>
							<input class="form-control mb-3" v-model="edit.name" required maxlength="64">
							<label class="form-label">Engine version</label>
							<input class="form-control mb-3" v-model="edit.engine_version" required>
							<label class="form-label">mtui version</label>
							<input class="form-control" v-model="edit.ui_version" required>
						</div>
						<div class="card-footer d-flex align-items-center justify-content-end gap-2">
							<span class="text-success" v-if="saved"><i class="fa fa-check"></i> Saved</span>
							<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
						</div>
					</fieldset>
				</form>
				<div class="card border-danger mt-3" v-if="!removing">
					<div class="card-header"><i class="fa fa-triangle-exclamation"></i> Danger zone</div>
					<div class="card-body">
						<div class="form-check mb-3">
							<input class="form-check-input" type="checkbox" id="purge" v-model="purge">
							<label class="form-check-label" for="purge">Also delete the world</label>
						</div>
						<button class="btn btn-outline-danger" @click="remove"><i class="fa fa-trash"></i> Remove server</button>
					</div>
				</div>
				<div class="card border-warning mt-3" v-if="removing && has_role('ADMIN')">
					<div class="card-header">Node gone?</div>
					<div class="card-body">
						<p class="small">Forget the server without waiting for its node.</p>
						<button class="btn btn-warning" @click="forget"><i class="fa fa-eraser"></i> Forget</button>
					</div>
				</div>
			</div>
		</div>
	</div>
</template>
