import { get_nodes } from '../../api/node.js';
import { format_ago } from '../../util/format.js';
import NodeState from '../NodeState.js';

export default {
	components: { "node-state": NodeState },
	data: () => ({ nodes: [] }),
	mounted: async function() {
		this.nodes = await get_nodes() || [];
	},
	methods: { format_ago },
	template: /*html*/`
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
				<td><node-state :state="n.state"/></td>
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
	`
};
