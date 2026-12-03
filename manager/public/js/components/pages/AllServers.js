import { get_all_servers } from '../../api/server.js';
import ServerTable from '../ServerTable.js';

export default {
	components: { "server-table": ServerTable },
	data: () => ({ views: [] }),
	mounted: async function() {
		this.views = await get_all_servers() || [];
	},
	template: /*html*/`
	<h4><i class="fa fa-cubes"></i> All servers</h4>
	<server-table :views="views" :show_owner="true"/>
	`
};
