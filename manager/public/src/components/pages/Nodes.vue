<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_nodes } from "../../api/node";
import { format_ago } from "../../util/format";
import type { Node } from "../../types";
import NodeState from "../NodeState.vue";
import PageHeader from "../PageHeader.vue";

const nodes = ref<Node[]>([]);
const loading = ref(true);
onMounted(async () => {
	try {
		nodes.value = await get_nodes() ?? [];
	} finally {
		loading.value = false;
	}
});
</script>

<template>
	<PageHeader title="Nodes" icon="fa-server" subtitle="Docker hosts running the agent">
		<template #actions>
			<router-link to="/admin/nodes/create" class="btn btn-primary">
				<i class="fa fa-plus"></i> Create node
			</router-link>
		</template>
	</PageHeader>
	<div class="card">
		<div class="table-responsive">
			<table class="table table-hover">
				<thead>
					<tr><th>Name</th><th>State</th><th>Address</th><th>Relay</th><th>Last seen</th><th>Agent</th><th>Docker</th></tr>
				</thead>
				<tbody>
					<tr v-for="n in nodes" :key="n.id">
						<td>
							<router-link :to="'/admin/nodes/' + n.id" class="fw-medium">{{n.name}}</router-link>
							<span class="text-body-secondary" v-if="n.alias"> ({{n.alias}})</span>
						</td>
						<td><NodeState :state="n.state"/></td>
						<td>{{n.ipv4}} {{n.ipv6}}</td>
						<td>
							<router-link v-if="n.relay_id" :to="'/admin/relays/' + n.relay_id">
								<i class="fa" :class="n.tunnel_connected ? 'fa-link text-success' : 'fa-link-slash text-body-secondary'"></i>
								relay
							</router-link>
							<span v-else class="text-body-secondary">direct</span>
						</td>
						<td>{{format_ago(n.last_seen)}}</td>
						<td>{{n.agent_version}}</td>
						<td>{{n.docker_version}}</td>
					</tr>
					<tr v-if="nodes.length == 0">
						<td colspan="7" class="lh-empty">
							<template v-if="loading"><i class="fa fa-spinner fa-spin"></i> Loading…</template>
							<template v-else><i class="fa fa-server d-block fs-3 mb-2"></i>No nodes yet.</template>
						</td>
					</tr>
				</tbody>
			</table>
		</div>
	</div>
</template>
