import { get_node, update_node, rotate_node_token, disable_node, enable_node, delete_node } from '../../api/node.js';
import { format_time, format_ago } from '../../util/format.js';
import NodeState from '../NodeState.js';
import NodeForm from '../NodeForm.js';
import InstallCommand from '../InstallCommand.js';

export default {
	props: ["id"],
	components: { "node-state": NodeState, "node-form": NodeForm, "install-command": InstallCommand },
	data: () => ({
		node: null,
		servers: [],
		edit: null,
		install_command: null,
		saved: false
	}),
	mounted: function() {
		this.load();
	},
	methods: {
		format_time,
		format_ago,
		load: async function() {
			const d = await get_node(this.id);
			this.node = d.node;
			this.servers = d.servers;
			this.edit = Object.assign({}, d.node);
		},
		save: async function() {
			this.node = await update_node(this.id, this.edit);
			this.saved = true;
		},
		rotate: async function() {
			if (!confirm("Rotate the token? The running agent loses access until it is reinstalled with the new command.")) {
				return;
			}
			const r = await rotate_node_token(this.id);
			this.node = r.node;
			this.install_command = r.install_command;
		},
		toggle_disabled: async function() {
			this.node = this.node.state == "DISABLED" ? await enable_node(this.id) : await disable_node(this.id);
		},
		remove: async function() {
			if (!confirm(`Delete node ${this.node.name}?`)) {
				return;
			}
			await delete_node(this.id);
			this.$router.push("/admin/nodes");
		}
	},
	template: /*html*/`
	<div v-if="node">
		<h4>
			<i class="fa fa-server"></i> {{node.name}}
			<node-state :state="node.state"/>
		</h4>
		<install-command v-if="install_command" :command="install_command"/>
		<div class="alert alert-warning" v-if="node.state == 'CREATED' && !install_command">
			Waiting for the agent to register. Lost the install command? Rotate the token to get a new one.
		</div>
		<div class="row">
			<div class="col-md-6">
				<table class="table">
					<tbody>
						<tr><th>ID</th><td><code>{{node.id}}</code></td></tr>
						<tr><th>Address</th><td>{{node.ipv4}} {{node.ipv6}}</td></tr>
						<tr><th>Last seen</th><td>{{format_ago(node.last_seen)}}</td></tr>
						<tr><th>Agent / Docker</th><td>{{node.agent_version || "-"}} / {{node.docker_version || "-"}}</td></tr>
						<tr><th>Created</th><td>{{format_time(node.created)}}</td></tr>
						<tr><th>Servers</th><td>{{servers.length}} / {{node.max_servers}}</td></tr>
						<tr><th>Revision</th><td>{{node.revision_applied}} applied of {{node.desired_revision}}</td></tr>
					</tbody>
				</table>
				<div class="d-flex gap-2">
					<button class="btn btn-warning" v-on:click="rotate"><i class="fa fa-key"></i> Rotate token</button>
					<button class="btn btn-secondary" v-on:click="toggle_disabled">
						<i class="fa" :class="node.state == 'DISABLED' ? 'fa-play' : 'fa-pause'"></i>
						{{ node.state == 'DISABLED' ? "Enable" : "Disable" }}
					</button>
					<button class="btn btn-danger" v-on:click="remove" :disabled="servers.length > 0"
						:title="servers.length > 0 ? 'Remove its servers first' : ''">
						<i class="fa fa-trash"></i> Delete
					</button>
				</div>
			</div>
			<div class="col-md-6">
				<form @submit.prevent="save" class="card p-3">
					<h5>Settings</h5>
					<node-form v-model="edit" :create="false"/>
					<div class="mt-3">
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
						<span class="text-success ms-2" v-if="saved"><i class="fa fa-check"></i> Saved</span>
					</div>
				</form>
			</div>
		</div>
		<h5 class="mt-4">Servers</h5>
		<table class="table table-sm">
			<thead><tr><th>Name</th><th>Port</th><th>State</th></tr></thead>
			<tbody>
				<tr v-for="s in servers" :key="s.id"><td><router-link :to="'/servers/' + s.id">{{s.name}}</router-link></td><td>{{s.port}}</td><td>{{s.state}}</td></tr>
				<tr v-if="servers.length == 0"><td colspan="3" class="text-muted">No servers on this node.</td></tr>
			</tbody>
		</table>
	</div>
	`
};
