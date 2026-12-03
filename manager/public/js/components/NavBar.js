import { logout, get_claims_store, is_logged_in, has_role } from '../service/login.js';

export default {
	methods: {
		has_role,
		logout: async function() {
			await logout();
			this.$router.push("/login");
		}
	},
	computed: {
		is_logged_in,
		claims: get_claims_store
	},
	template: /*html*/`
	<nav class="navbar navbar-expand-lg bg-body-tertiary">
		<div class="container">
			<router-link to="/" class="navbar-brand">
				<img src="assets/luanti-hosting-80px.png" height="32">
				Luanti hosting
			</router-link>
			<ul class="navbar-nav me-auto">
				<li class="nav-item" v-if="is_logged_in">
					<router-link to="/servers" class="nav-link">
						<i class="fa fa-cubes"></i> My servers
					</router-link>
				</li>
				<li class="nav-item" v-if="has_role('ADMIN')">
					<router-link to="/admin/nodes" class="nav-link">
						<i class="fa fa-server"></i> Nodes
					</router-link>
				</li>
				<li class="nav-item" v-if="has_role('ADMIN')">
					<router-link to="/admin/servers" class="nav-link">
						<i class="fa fa-list"></i> All servers
					</router-link>
				</li>
				<li class="nav-item" v-if="has_role('ADMIN')">
					<router-link to="/admin/users" class="nav-link">
						<i class="fa fa-users"></i> Users
					</router-link>
				</li>
			</ul>
			<div class="d-flex gap-2">
				<router-link to="/login" class="btn btn-primary" v-if="!is_logged_in">
					<i class="fa fa-right-to-bracket"></i> Login
				</router-link>
				<router-link to="/profile" class="btn btn-outline-secondary" v-if="claims">
					<i class="fa fa-user"></i> {{claims.name}}
					<span class="badge bg-warning text-dark" v-if="claims.role == 'ADMIN'">admin</span>
				</router-link>
				<button class="btn btn-secondary" v-on:click="logout" v-if="is_logged_in">
					<i class="fa fa-right-from-bracket"></i> Logout
				</button>
			</div>
		</div>
	</nav>
	`
};
