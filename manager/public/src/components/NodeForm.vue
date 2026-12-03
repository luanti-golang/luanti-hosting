<script setup lang="ts">
// edits node settings; the name is only editable on create
import type { NodeSettings } from "../types";

defineProps<{ create: boolean }>();
const n = defineModel<NodeSettings>({ required: true });
</script>

<template>
	<div class="row g-2">
		<div class="col-md-6">
			<label class="form-label">Name (DNS label)</label>
			<input class="form-control" v-model="n.name" :disabled="!create" placeholder="node-1"
				pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" maxlength="63" required>
		</div>
		<div class="col-md-6">
			<label class="form-label">Alias</label>
			<input class="form-control" v-model="n.alias" placeholder="Display name">
		</div>
		<div class="col-md-4">
			<label class="form-label">Max servers</label>
			<input class="form-control" type="number" min="0" v-model.number="n.max_servers">
			<div class="form-text">0 drains the node: it keeps its servers but gets no new ones.</div>
		</div>
		<div class="col-md-4">
			<label class="form-label">Port range start</label>
			<input class="form-control" type="number" min="1024" max="65535" v-model.number="n.port_range_start">
		</div>
		<div class="col-md-4">
			<label class="form-label">Port range end</label>
			<input class="form-control" type="number" min="1024" max="65535" v-model.number="n.port_range_end">
		</div>
	</div>
</template>
