<script setup lang="ts">
import { ref } from "vue";
import { create_relay } from "../../api/relay";
import type { RelayInstall, RelaySettings } from "../../types";
import RelayForm from "../RelayForm.vue";
import ComposeFile from "../ComposeFile.vue";
import PageHeader from "../PageHeader.vue";
import { new_compose_options } from "../../util/compose";

const relay = ref<RelaySettings>({
	name: "", alias: "", port_range_start: 30000, port_range_end: 30049, tunnel_port: 7400,
	...new_compose_options()
});
const result = ref<RelayInstall | null>(null);

async function create() {
	result.value = await create_relay(relay.value);
}
</script>

<template>
	<PageHeader title="Create relay" icon="fa-tower-broadcast" subtitle="Register a public host that players reach the servers through"/>
	<form @submit.prevent="create" v-if="!result" class="card">
		<div class="card-body">
			<RelayForm v-model="relay" :create="true"/>
		</div>
		<div class="card-footer d-flex justify-content-end gap-2">
			<router-link to="/admin/relays" class="btn btn-outline-secondary">Cancel</router-link>
			<button type="submit" class="btn btn-primary"><i class="fa fa-plus"></i> Create</button>
		</div>
	</form>
	<div v-else>
		<ComposeFile :compose="result.compose"/>
		<router-link :to="'/admin/relays/' + result.relay.id" class="btn btn-primary">
			Go to relay {{result.relay.name}} <i class="fa fa-arrow-right"></i>
		</router-link>
	</div>
</template>
