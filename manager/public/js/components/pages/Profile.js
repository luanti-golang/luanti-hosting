import { get_profile } from '../../api/user.js';

export default {
	data: () => ({ user: null }),
	mounted: async function() {
		this.user = await get_profile();
	},
	methods: {
		format_time: ts => ts ? new Date(ts * 1000).toLocaleString() : "-"
	},
	template: /*html*/`
	<div class="card p-4" v-if="user">
		<h4><i class="fa fa-user"></i> {{user.name}}</h4>
		<table class="table">
			<tbody>
				<tr><th>Account type</th><td>{{user.type}}</td></tr>
				<tr><th>Role</th><td>{{user.role}}</td></tr>
				<tr><th>Created</th><td>{{format_time(user.created)}}</td></tr>
				<tr><th>Last login</th><td>{{format_time(user.lastlogin)}}</td></tr>
			</tbody>
		</table>
	</div>
	`
};
