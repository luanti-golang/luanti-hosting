import { get_users } from '../../api/user.js';

export default {
	data: () => ({ users: [] }),
	mounted: async function() {
		this.users = await get_users() || [];
	},
	methods: {
		format_time: ts => ts ? new Date(ts * 1000).toLocaleString() : "-"
	},
	template: /*html*/`
	<h4><i class="fa fa-users"></i> Users</h4>
	<table class="table table-striped">
		<thead>
			<tr><th>Name</th><th>Type</th><th>Role</th><th>Last login</th></tr>
		</thead>
		<tbody>
			<tr v-for="u in users" :key="u.id">
				<td>{{u.name}}</td>
				<td>{{u.type}}</td>
				<td>{{u.role}}</td>
				<td>{{format_time(u.lastlogin)}}</td>
			</tr>
		</tbody>
	</table>
	`
};
