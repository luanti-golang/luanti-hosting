import ServerState from './ServerState.js';

// a list of server views ({server, address, node_name})
export default {
	props: ["views", "show_owner"],
	components: { "server-state": ServerState },
	template: /*html*/`
	<table class="table table-striped">
		<thead>
			<tr><th>Name</th><th>State</th><th>Address</th><th>Node</th><th>Engine</th><th v-if="show_owner">Owner</th></tr>
		</thead>
		<tbody>
			<tr v-for="v in views" :key="v.server.id">
				<td><router-link :to="'/servers/' + v.server.id">{{v.server.name}}</router-link></td>
				<td><server-state :state="v.server.state"/></td>
				<td><code v-if="v.address.game_address">{{v.address.game_address}}</code><span v-else class="text-muted">-</span></td>
				<td>{{v.node_name}}</td>
				<td>{{v.server.engine_version}}</td>
				<td v-if="show_owner"><code>{{v.server.user_id}}</code></td>
			</tr>
			<tr v-if="views.length == 0">
				<td :colspan="show_owner ? 6 : 5" class="text-muted">No servers yet.</td>
			</tr>
		</tbody>
	</table>
	`
};
