import { get_servers } from '../../api/server.js';
import ServerTable from '../ServerTable.js';

export default {
	components: { "server-table": ServerTable },
	data: () => ({ views: [] }),
	mounted: async function() {
		this.views = await get_servers() || [];
	},
	template: /*html*/`
	<div class="d-flex justify-content-between align-items-center">
		<h4><i class="fa fa-cubes"></i> My servers</h4>
		<router-link to="/servers/create" class="btn btn-success">
			<i class="fa fa-plus"></i> Create server
		</router-link>
	</div>
	<server-table :views="views"/>
	`
};
