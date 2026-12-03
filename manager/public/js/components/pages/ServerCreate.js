import { create_server, get_node_choices } from '../../api/server.js';
import { get_info_store } from '../../service/info.js';
import { get_claims_store } from '../../service/login.js';

// "My World!" -> "my-world"
const to_label = s => s.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "").substring(0, 63);

export default {
	data: function() {
		const info = get_info_store();
		return {
			nodes: [],
			label_edited: false,
			busy: false,
			server: {
				name: "",
				dns_name: "",
				node_id: "",
				engine_version: info.default_engine_version || "",
				ui_version: info.default_ui_version || "",
				admin: ""
			}
		};
	},
	mounted: async function() {
		this.nodes = await get_node_choices() || [];
	},
	computed: {
		claims: get_claims_store
	},
	watch: {
		"server.name": function(name) {
			if (!this.label_edited) {
				this.server.dns_name = to_label(name);
			}
		}
	},
	methods: {
		create: async function() {
			this.busy = true;
			try {
				const v = await create_server(this.server);
				this.$router.push("/servers/" + v.server.id);
			} finally {
				this.busy = false;
			}
		}
	},
	template: /*html*/`
	<h4><i class="fa fa-cubes"></i> Create server</h4>
	<div class="alert alert-warning" v-if="nodes.length == 0">
		No node has room for a new server right now.
	</div>
	<form @submit.prevent="create" class="card p-3">
		<div class="row g-3">
			<div class="col-md-6">
				<label class="form-label">Name</label>
				<input class="form-control" v-model="server.name" required maxlength="64" placeholder="My world">
			</div>
			<div class="col-md-6">
				<label class="form-label">Address name</label>
				<input class="form-control" v-model="server.dns_name" @input="label_edited = true" required
					pattern="[a-z0-9]([a-z0-9-]*[a-z0-9])?" maxlength="63">
				<div class="form-text">Part of the server's address: lower case letters, digits and '-'.</div>
			</div>
			<div class="col-md-4">
				<label class="form-label">Node</label>
				<select class="form-select" v-model="server.node_id">
					<option value="">Automatic</option>
					<option v-for="n in nodes" :key="n.id" :value="n.id">
						{{n.alias || n.name}} ({{n.free}} free)
					</option>
				</select>
			</div>
			<div class="col-md-4">
				<label class="form-label">Engine version</label>
				<input class="form-control" v-model="server.engine_version" required>
				<div class="form-text">Tag of <code>ghcr.io/luanti-org/luanti</code></div>
			</div>
			<div class="col-md-4">
				<label class="form-label">mtui version</label>
				<input class="form-control" v-model="server.ui_version" required>
				<div class="form-text">Tag of <code>ghcr.io/minetest-go/mtui</code></div>
			</div>
			<div class="col-md-4">
				<label class="form-label">In-game admin</label>
				<input class="form-control" v-model="server.admin" :placeholder="claims ? claims.name : ''" maxlength="20">
				<div class="form-text">Defaults to your user name.</div>
			</div>
		</div>
		<div class="mt-3">
			<button type="submit" class="btn btn-success" :disabled="busy || nodes.length == 0">
				<i class="fa fa-plus"></i> Create
			</button>
		</div>
	</form>
	`
};
