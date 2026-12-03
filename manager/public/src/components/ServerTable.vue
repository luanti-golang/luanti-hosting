<script setup lang="ts">
// a list of server views
import type { ServerView } from "../types";
import ServerState from "./ServerState.vue";

defineProps<{ views: ServerView[], show_owner?: boolean, loading?: boolean }>();
</script>

<template>
	<div class="card">
		<div class="table-responsive">
			<table class="table table-hover">
				<thead>
					<tr><th>Name</th><th>State</th><th>Address</th><th>Node</th><th>Engine</th><th v-if="show_owner">Owner</th></tr>
				</thead>
				<tbody>
					<tr v-for="v in views" :key="v.server.id">
						<td><router-link :to="'/servers/' + v.server.id" class="fw-medium">{{v.server.name}}</router-link></td>
						<td><ServerState :state="v.server.state"/></td>
						<td><code v-if="v.address.game_address">{{v.address.game_address}}</code><span v-else class="text-body-secondary">-</span></td>
						<td>{{v.node_name}}</td>
						<td>{{v.server.engine_version}}</td>
						<td v-if="show_owner"><code>{{v.server.user_id}}</code></td>
					</tr>
					<tr v-if="views.length == 0">
						<td :colspan="show_owner ? 6 : 5" class="lh-empty">
							<template v-if="loading"><i class="fa fa-spinner fa-spin"></i> Loading…</template>
							<template v-else><i class="fa fa-cubes d-block fs-3 mb-2"></i>No servers yet.</template>
						</td>
					</tr>
				</tbody>
			</table>
		</div>
	</div>
</template>
