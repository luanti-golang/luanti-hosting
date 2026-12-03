<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { create_server, get_node_choices } from "../../api/server";
import { get_info_store } from "../../service/info";
import { get_claims_store } from "../../service/login";
import type { NodeChoice, ServerCreate } from "../../types";
import PageHeader from "../PageHeader.vue";

// "My World!" -> "my-world"
const to_label = (s: string) => s.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "").substring(0, 63);

const router = useRouter();
const info = get_info_store();
const claims = computed(get_claims_store);

const nodes = ref<NodeChoice[]>([]);
const label_edited = ref(false);
const busy = ref(false);
const server = ref<ServerCreate>({
	name: "",
	dns_name: "",
	node_id: "",
	engine_version: info.default_engine_version || "",
	ui_version: info.default_ui_version || "",
	admin: ""
});

watch(() => server.value.name, name => {
	if (!label_edited.value) {
		server.value.dns_name = to_label(name);
	}
});

async function create() {
	busy.value = true;
	try {
		const v = await create_server(server.value);
		if (v) {
			router.push("/servers/" + v.server.id);
		}
	} finally {
		busy.value = false;
	}
}

onMounted(async () => nodes.value = await get_node_choices() ?? []);
</script>

<template>
	<PageHeader title="Create server" icon="fa-cubes" subtitle="Set up a new Luanti server with mtui"/>
	<div class="alert alert-warning" v-if="nodes.length == 0">
		<i class="fa fa-triangle-exclamation"></i> No node has room for a new server right now.
	</div>
	<form @submit.prevent="create" class="card">
		<div class="card-body">
			<div class="row g-3">
				<div class="col-md-6">
					<label class="form-label">Name</label>
					<input class="form-control" v-model="server.name" required maxlength="64" placeholder="My world">
				</div>
				<div class="col-md-6">
					<label class="form-label">Address name</label>
					<input class="form-control" v-model="server.dns_name" @input="label_edited = true" required
						pattern="[a-z0-9]([a-z0-9-]*[a-z0-9])?" maxlength="63">
					<div class="form-text">Part of the server's address: lower case letters, digits and '-'.</div>
				</div>
				<div class="col-md-4">
					<label class="form-label">Node</label>
					<select class="form-select" v-model="server.node_id">
						<option value="">Automatic</option>
						<option v-for="n in nodes" :key="n.id" :value="n.id">
							{{n.alias || n.name}} ({{n.free}} free)
						</option>
					</select>
				</div>
				<div class="col-md-4">
					<label class="form-label">Engine version</label>
					<input class="form-control" v-model="server.engine_version" required>
					<div class="form-text">Tag of <code>ghcr.io/luanti-org/luanti</code></div>
				</div>
				<div class="col-md-4">
					<label class="form-label">mtui version</label>
					<input class="form-control" v-model="server.ui_version" required>
					<div class="form-text">Tag of <code>ghcr.io/luanti-golang/mtui</code></div>
				</div>
				<div class="col-md-4">
					<label class="form-label">In-game admin</label>
					<input class="form-control" v-model="server.admin" :placeholder="claims ? claims.name : ''" maxlength="20">
					<div class="form-text">Defaults to your user name.</div>
				</div>
			</div>
		</div>
		<div class="card-footer d-flex justify-content-end gap-2">
			<router-link to="/servers" class="btn btn-outline-secondary">Cancel</router-link>
			<button type="submit" class="btn btn-primary" :disabled="busy || nodes.length == 0">
				<i class="fa" :class="busy ? 'fa-spinner fa-spin' : 'fa-plus'"></i> Create
			</button>
		</div>
	</form>
</template>
