<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_relays } from "../../api/relay";
import { format_ago } from "../../util/format";
import type { RelaySummary } from "../../types";
import RelayState from "../RelayState.vue";
import PageHeader from "../PageHeader.vue";

const relays = ref<RelaySummary[]>([]);
const loading = ref(true);
onMounted(async () => {
	try {
		relays.value = await get_relays() ?? [];
	} finally {
		loading.value = false;
	}
});
</script>

<template>
	<PageHeader title="Relays" icon="fa-tower-broadcast" subtitle="Hosts with a public address that forward traffic to nodes behind NAT">
		<template #actions>
			<router-link to="/admin/relays/create" class="btn btn-primary">
				<i class="fa fa-plus"></i> Create relay
			</router-link>
		</template>
	</PageHeader>
	<div class="card">
		<div class="table-responsive">
			<table class="table table-hover">
				<thead>
					<tr><th>Name</th><th>State</th><th>Address</th><th>Last seen</th><th>Version</th><th>Nodes</th><th>Routes</th></tr>
				</thead>
				<tbody>
					<tr v-for="r in relays" :key="r.id">
						<td>
							<router-link :to="'/admin/relays/' + r.id" class="fw-medium">{{r.name}}</router-link>
							<span class="text-body-secondary" v-if="r.alias"> ({{r.alias}})</span>
						</td>
						<td><RelayState :state="r.state"/></td>
						<td>{{r.public_ipv4}} {{r.public_ipv6}}</td>
						<td>{{format_ago(r.last_seen)}}</td>
						<td>{{r.relay_version}}</td>
						<td>{{r.node_count}}</td>
						<td>{{r.route_count}} / {{r.port_range_end - r.port_range_start + 1}}</td>
					</tr>
					<tr v-if="relays.length == 0">
						<td colspan="7" class="lh-empty">
							<template v-if="loading"><i class="fa fa-spinner fa-spin"></i> Loading…</template>
							<template v-else><i class="fa fa-tower-broadcast d-block fs-3 mb-2"></i>No relays yet.</template>
						</td>
					</tr>
				</tbody>
			</table>
		</div>
	</div>
</template>
