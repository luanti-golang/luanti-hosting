<script setup lang="ts">
// edits node settings; the name and the relay are only editable on create
import type { NodeSettings, RelaySummary } from "../types";
import VersionInput from "./VersionInput.vue";

defineProps<{ create: boolean, relays?: RelaySummary[], latest?: string }>();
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
		<div class="col-md-8" v-if="!create">
			<label class="form-label">Agent version override</label>
			<VersionInput v-model="n.agent_version_override" :latest="latest" placeholder="follow the global version"/>
			<div class="form-text">
				An image tag or digest this node's agent runs instead of the
				<router-link to="/admin/updates">global version</router-link>: try a release here first, or hold the node back.
			</div>
		</div>
		<div class="col-md-8" v-if="create">
			<label class="form-label">Relay</label>
			<select class="form-select" v-model="n.relay_id" required>
				<option value="" disabled>Choose a relay</option>
				<option v-for="r in relays" :key="r.id" :value="r.id" :disabled="r.state == 'DISABLED'">
					{{r.name}} ({{r.state}}, {{r.route_count}} / {{r.port_range_end - r.port_range_start + 1}} ports used)
				</option>
			</select>
			<div class="form-text">
				Players reach the node's servers only through its relay. The node needs no public address
				and no open ports.
				<router-link to="/admin/relays/create" v-if="relays && relays.length == 0">Create a relay first.</router-link>
			</div>
		</div>
	</div>
</template>
