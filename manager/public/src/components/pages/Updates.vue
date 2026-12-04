<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { get_update_settings, set_update_settings } from "../../api/update";
import { get_nodes } from "../../api/node";
import { get_relays } from "../../api/relay";
import type { Node, RelaySummary, UpdateSettings } from "../../types";
import { image_version, update_target } from "../../util/update";
import PageHeader from "../PageHeader.vue";
import UpdateStatus from "../UpdateStatus.vue";
import VersionInput from "../VersionInput.vue";

const settings = ref<UpdateSettings | null>(null);
const nodes = ref<Node[]>([]);
const relays = ref<RelaySummary[]>([]);
const saved = ref(false);

async function load() {
	const [s, n, r] = await Promise.all([get_update_settings(), get_nodes(), get_relays()]);
	settings.value = s ?? null;
	nodes.value = n ?? [];
	relays.value = r ?? [];
}

async function save() {
	if (!settings.value) {
		return;
	}
	saved.value = false;
	const s = await set_update_settings(settings.value);
	if (s) {
		settings.value = s;
		saved.value = true;
	}
}

function outdated(image: string, target: string) {
	return target != "" && image_version(image) != target;
}
const pending_nodes = computed(() => nodes.value.filter(n =>
	outdated(n.agent_image, update_target(n.agent_version_override, settings.value?.agent_version ?? ""))).length);
const pending_relays = computed(() => relays.value.filter(r =>
	outdated(r.relay_image, update_target(r.relay_version_override, settings.value?.relay_version ?? ""))).length);

onMounted(load);
</script>

<template>
	<PageHeader title="Updates" icon="fa-cloud-arrow-down" subtitle="Versions of the agents and relays">
		<template #actions>
			<button class="btn btn-outline-secondary" @click="load"><i class="fa fa-rotate"></i> Refresh</button>
		</template>
	</PageHeader>
	<form class="card" @submit.prevent="save" v-if="settings">
		<div class="card-header">Global versions</div>
		<div class="card-body">
			<p class="small text-body-secondary">
				Agents and relays ask for their version every minute and replace their own container when it changes:
				a helper container starts the new image with the same settings and rolls back if it does not come up.
				A version is an image tag or a <code>sha256:</code> digest; prefer fixed tags over moving ones like
				<code>latest</code>. Each keeps the image repository it was installed from. Empty turns automatic
				updates off. To try a version on one node or relay first, set its override on its page.
				Upgrade the manager first, then relays, then agents. <em>Latest</em> fills in the version of this
				manager<span v-if="settings.latest_version"> (<code>{{settings.latest_version}}</code>)</span>: the same build
				of the agent and relay; save to roll it out.
			</p>
			<div class="row g-2">
				<div class="col-md-6">
					<label class="form-label">Agent version</label>
					<VersionInput v-model="settings.agent_version" :latest="settings.latest_version" placeholder="off"/>
					<div class="form-text">New installs: <code>{{settings.agent_repository}}</code></div>
				</div>
				<div class="col-md-6">
					<label class="form-label">Relay version</label>
					<VersionInput v-model="settings.relay_version" :latest="settings.latest_version" placeholder="off"/>
					<div class="form-text">New installs: <code>{{settings.relay_repository}}</code></div>
				</div>
			</div>
			<div class="alert alert-warning small mt-3 mb-0">
				<i class="fa fa-triangle-exclamation"></i>
				An agent update briefly drops its tunnel: players on the node's servers are disconnected. A relay
				update interrupts every server behind it.
			</div>
		</div>
		<div class="card-footer d-flex align-items-center justify-content-end gap-2">
			<span class="text-success" v-if="saved"><i class="fa fa-check"></i> Saved</span>
			<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
		</div>
	</form>
	<div class="card mt-3" v-if="settings">
		<div class="card-header">Relays <span class="badge bg-warning text-dark ms-1" v-if="pending_relays">{{pending_relays}} pending</span></div>
		<div class="table-responsive">
			<table class="table table-hover">
				<thead><tr><th>Relay</th><th>Image</th><th>Wanted</th><th>Status</th></tr></thead>
				<tbody>
					<tr v-for="r in relays" :key="r.id">
						<td><router-link :to="'/admin/relays/' + r.id" class="fw-medium">{{r.name}}</router-link></td>
						<td><code>{{r.relay_image || "-"}}</code></td>
						<td>
							{{update_target(r.relay_version_override, settings.relay_version) || "-"}}
							<span class="badge bg-secondary" v-if="r.relay_version_override">override</span>
						</td>
						<td>
							<UpdateStatus :image="r.relay_image" :target="update_target(r.relay_version_override, settings.relay_version)"
								:state="r.update_state" :message="r.update_message"/>
							<div class="small text-danger" v-if="r.update_state == 'FAILED'">{{r.update_message}}</div>
						</td>
					</tr>
					<tr v-if="relays.length == 0"><td colspan="4" class="lh-empty">No relays.</td></tr>
				</tbody>
			</table>
		</div>
	</div>
	<div class="card mt-3" v-if="settings">
		<div class="card-header">Nodes <span class="badge bg-warning text-dark ms-1" v-if="pending_nodes">{{pending_nodes}} pending</span></div>
		<div class="table-responsive">
			<table class="table table-hover">
				<thead><tr><th>Node</th><th>Image</th><th>Wanted</th><th>Status</th></tr></thead>
				<tbody>
					<tr v-for="n in nodes" :key="n.id">
						<td><router-link :to="'/admin/nodes/' + n.id" class="fw-medium">{{n.name}}</router-link></td>
						<td><code>{{n.agent_image || "-"}}</code></td>
						<td>
							{{update_target(n.agent_version_override, settings.agent_version) || "-"}}
							<span class="badge bg-secondary" v-if="n.agent_version_override">override</span>
						</td>
						<td>
							<UpdateStatus :image="n.agent_image" :target="update_target(n.agent_version_override, settings.agent_version)"
								:state="n.update_state" :message="n.update_message"/>
							<div class="small text-danger" v-if="n.update_state == 'FAILED'">{{n.update_message}}</div>
						</td>
					</tr>
					<tr v-if="nodes.length == 0"><td colspan="4" class="lh-empty">No nodes.</td></tr>
				</tbody>
			</table>
		</div>
	</div>
</template>
