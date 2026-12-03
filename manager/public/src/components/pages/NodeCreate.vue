<script setup lang="ts">
import { ref } from "vue";
import { create_node } from "../../api/node";
import type { NodeInstall, NodeSettings } from "../../types";
import NodeForm from "../NodeForm.vue";
import InstallCommand from "../InstallCommand.vue";

const node = ref<NodeSettings>({ name: "", alias: "", max_servers: 10, port_range_start: 30000, port_range_end: 30999 });
const result = ref<NodeInstall | null>(null);

async function create() {
	result.value = await create_node(node.value);
}
</script>

<template>
	<h4><i class="fa fa-server"></i> Create node</h4>
	<form @submit.prevent="create" v-if="!result" class="card p-3">
		<NodeForm v-model="node" :create="true"/>
		<div class="mt-3">
			<button type="submit" class="btn btn-success"><i class="fa fa-plus"></i> Create</button>
		</div>
	</form>
	<div v-else>
		<InstallCommand :command="result.install_command"/>
		<router-link :to="'/admin/nodes/' + result.node.id" class="btn btn-secondary">
			Go to node {{result.node.name}}
		</router-link>
	</div>
</template>
