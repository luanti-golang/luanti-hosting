<script setup lang="ts">
import { onMounted, ref } from "vue";
import { create_node } from "../../api/node";
import { get_relays } from "../../api/relay";
import type { NodeInstall, NodeSettings, RelaySummary } from "../../types";
import NodeForm from "../NodeForm.vue";
import InstallCommand from "../InstallCommand.vue";
import PageHeader from "../PageHeader.vue";

const node = ref<NodeSettings>({ name: "", alias: "", max_servers: 10, relay_id: "" });
const relays = ref<RelaySummary[]>([]);
const result = ref<NodeInstall | null>(null);

onMounted(async () => {
	relays.value = await get_relays() ?? [];
	const usable = relays.value.filter(r => r.state != "DISABLED");
	if (usable.length == 1) {
		node.value.relay_id = usable[0].id;
	}
});

async function create() {
	result.value = await create_node(node.value);
}
</script>

<template>
	<PageHeader title="Create node" icon="fa-server" subtitle="Register a new docker host for servers"/>
	<form @submit.prevent="create" v-if="!result" class="card">
		<div class="card-body">
			<NodeForm v-model="node" :create="true" :relays="relays"/>
		</div>
		<div class="card-footer d-flex justify-content-end gap-2">
			<router-link to="/admin/nodes" class="btn btn-outline-secondary">Cancel</router-link>
			<button type="submit" class="btn btn-primary"><i class="fa fa-plus"></i> Create</button>
		</div>
	</form>
	<div v-else>
		<InstallCommand :command="result.install_command"/>
		<router-link :to="'/admin/nodes/' + result.node.id" class="btn btn-primary">
			Go to node {{result.node.name}} <i class="fa fa-arrow-right"></i>
		</router-link>
	</div>
</template>
