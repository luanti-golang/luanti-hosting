import { create_node } from '../../api/node.js';
import NodeForm from '../NodeForm.js';
import InstallCommand from '../InstallCommand.js';

export default {
	components: { "node-form": NodeForm, "install-command": InstallCommand },
	data: () => ({
		node: { name: "", alias: "", max_servers: 10, port_range_start: 30000, port_range_end: 30999 },
		result: null
	}),
	methods: {
		create: async function() {
			this.result = await create_node(this.node);
		}
	},
	template: /*html*/`
	<h4><i class="fa fa-server"></i> Create node</h4>
	<form @submit.prevent="create" v-if="!result" class="card p-3">
		<node-form v-model="node" :create="true"/>
		<div class="mt-3">
			<button type="submit" class="btn btn-success"><i class="fa fa-plus"></i> Create</button>
		</div>
	</form>
	<div v-else>
		<install-command :command="result.install_command"/>
		<router-link :to="'/admin/nodes/' + result.node.id" class="btn btn-secondary">
			Go to node {{result.node.name}}
		</router-link>
	</div>
	`
};
