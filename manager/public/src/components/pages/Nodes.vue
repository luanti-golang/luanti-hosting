<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_nodes } from "../../api/node";
import { format_ago } from "../../util/format";
import type { Node } from "../../types";
import NodeState from "../NodeState.vue";

const nodes = ref<Node[]>([]);
onMounted(async () => nodes.value = await get_nodes() ?? []);
</script>

<template>
	<div class="d-flex justify-content-between align-items-center">
		<h4><i class="fa fa-server"></i> Nodes</h4>
		<router-link to="/admin/nodes/create" class="btn btn-success">
			<i class="fa fa-plus"></i> Create node
		</router-link>
	</div>
	<table class="table table-striped">
		<thead>
			<tr><th>Name</th><th>State</th><th>Address</th><th>Last seen</th><th>Agent</th><th>Docker</th></tr>
		</thead>
		<tbody>
			<tr v-for="n in nodes" :key="n.id">
				<td>
					<router-link :to="'/admin/nodes/' + n.id">{{n.name}}</router-link>
					<span class="text-muted" v-if="n.alias"> ({{n.alias}})</span>
				</td>
				<td><NodeState :state="n.state"/></td>
				<td>{{n.ipv4}} {{n.ipv6}}</td>
				<td>{{format_ago(n.last_seen)}}</td>
				<td>{{n.agent_version}}</td>
				<td>{{n.docker_version}}</td>
			</tr>
			<tr v-if="nodes.length == 0">
				<td colspan="6" class="text-muted">No nodes yet.</td>
			</tr>
		</tbody>
	</table>
</template>
