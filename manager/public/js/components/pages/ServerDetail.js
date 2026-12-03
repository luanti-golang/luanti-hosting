import { get_server, update_server, delete_server, forget_server } from '../../api/server.js';
import { has_role } from '../../service/login.js';
import { format_time, format_ago } from '../../util/format.js';
import ServerState from '../ServerState.js';

export default {
	props: ["id"],
	components: { "server-state": ServerState },
	data: () => ({
		view: null,
		edit: null,
		saved: false,
		purge: false,
		timer: null
	}),
	mounted: function() {
		this.load();
		// state changes arrive with the agent's status reports
		this.timer = setInterval(() => this.refresh(), 5000);
	},
	unmounted: function() {
		clearInterval(this.timer);
	},
	computed: {
		server: function() { return this.view && this.view.server; },
		removing: function() { return this.server && this.server.state == "REMOVING"; }
	},
	methods: {
		has_role,
		format_time,
		format_ago,
		load: async function() {
			this.view = await get_server(this.id);
			const s = this.view.server;
			this.edit = { name: s.name, engine_version: s.engine_version, ui_version: s.ui_version };
		},
		refresh: async function() {
			try {
				this.view = await get_server(this.id);
			} catch (e) {
				// gone after the removal finished
				clearInterval(this.timer);
				this.$router.push("/servers");
			}
		},
		save: async function() {
			if (this.edit.engine_version != this.server.engine_version &&
				!confirm("Changing the engine version restarts the server. Continue?")) {
				return;
			}
			this.view = await update_server(this.id, this.edit);
			this.saved = true;
		},
		remove: async function() {
			const what = this.purge ? "and delete its world for good" : "(the world is kept in the node's trash)";
			if (!confirm(`Remove server ${this.server.name} ${what}?`)) {
				return;
			}
			this.view = await delete_server(this.id, this.purge);
		},
		forget: async function() {
			if (!confirm("Forget this server without waiting for its node? Anything still running there stays.")) {
				return;
			}
			clearInterval(this.timer);
			await forget_server(this.id);
			this.$router.push("/admin/servers");
		}
	},
	template: /*html*/`
	<div v-if="server">
		<h4>
			<i class="fa fa-cubes"></i> {{server.name}}
			<server-state :state="server.state"/>
		</h4>
		<div class="alert alert-warning" v-if="server.state == 'SETUP'">
			Install a game in mtui to start the server.
		</div>
		<div class="alert alert-info" v-if="removing">
			Removing: waiting for the node to remove the containers.
		</div>
		<div class="alert alert-danger" v-if="server.state == 'ERROR'">{{server.status_message}}</div>
		<div class="row">
			<div class="col-md-6">
				<table class="table">
					<tbody>
						<tr>
							<th>Game address</th>
							<td>
								<code v-if="view.address.game_address">{{view.address.game_address}}</code>
								<span class="text-muted" v-else>known once the node has registered</span>
							</td>
						</tr>
						<tr>
							<th>mtui</th>
							<td>
								<a :href="view.address.ui_url" target="_blank" v-if="view.address.ui_url">{{view.address.ui_url}}</a>
								<span v-else>-</span>
							</td>
						</tr>
						<tr><th>Status</th><td>{{server.status_message || "-"}}</td></tr>
						<tr>
							<th>Engine</th>
							<td>
								{{server.engine_state || "-"}}
								<span v-if="server.engine_restarts" class="text-warning">({{server.engine_restarts}} restarts)</span>
								<div class="text-muted small">{{server.engine_image}}</div>
							</td>
						</tr>
						<tr>
							<th>mtui container</th>
							<td>{{server.ui_state || "-"}} <div class="text-muted small">{{server.ui_image}}</div></td>
						</tr>
						<tr><th>Last report</th><td>{{format_ago(server.status_updated)}}</td></tr>
						<tr><th>Node</th><td>{{view.node_name}}</td></tr>
						<tr><th>In-game admin</th><td>{{server.admin}}</td></tr>
						<tr><th>Created</th><td>{{format_time(server.created)}}</td></tr>
					</tbody>
				</table>
			</div>
			<div class="col-md-6">
				<form @submit.prevent="save" class="card p-3 mb-3">
					<h5>Settings</h5>
					<fieldset :disabled="removing">
						<label class="form-label">Name</label>
						<input class="form-control mb-2" v-model="edit.name" required maxlength="64">
						<label class="form-label">Engine version</label>
						<input class="form-control mb-2" v-model="edit.engine_version" required>
						<label class="form-label">mtui version</label>
						<input class="form-control mb-2" v-model="edit.ui_version" required>
						<button type="submit" class="btn btn-primary"><i class="fa fa-save"></i> Save</button>
						<span class="text-success ms-2" v-if="saved"><i class="fa fa-check"></i> Saved</span>
					</fieldset>
				</form>
				<div class="card p-3 border-danger" v-if="!removing">
					<h5>Remove</h5>
					<div class="form-check mb-2">
						<input class="form-check-input" type="checkbox" id="purge" v-model="purge">
						<label class="form-check-label" for="purge">Also delete the world</label>
					</div>
					<div>
						<button class="btn btn-danger" v-on:click="remove"><i class="fa fa-trash"></i> Remove server</button>
					</div>
				</div>
				<div class="card p-3 border-warning" v-if="removing && has_role('ADMIN')">
					<h5>Node gone?</h5>
					<p class="small">Forget the server without waiting for its node.</p>
					<div><button class="btn btn-warning" v-on:click="forget"><i class="fa fa-eraser"></i> Forget</button></div>
				</div>
			</div>
		</div>
	</div>
	`
};
