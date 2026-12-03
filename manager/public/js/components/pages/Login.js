import { login, is_logged_in } from '../../service/login.js';
import { get_info_store } from '../../service/info.js';

export default {
	data: () => ({
		username: "",
		password: "",
		login_error: false
	}),
	computed: {
		is_logged_in,
		info: get_info_store
	},
	methods: {
		login: async function() {
			const ok = await login(this.username, this.password);
			this.login_error = !ok;
			if (ok) {
				this.$router.push("/profile");
			}
		}
	},
	template: /*html*/`
	<div class="row justify-content-center">
		<div class="col-md-8 card p-4" v-if="!is_logged_in">
			<div class="row">
				<div class="col-md-6">
					<h5>Login with username and password</h5>
					<form @submit.prevent="login" class="d-grid gap-2">
						<input type="text" class="form-control" placeholder="Username" autocomplete="username"
							v-model="username" :class="{'is-invalid': login_error}"/>
						<input type="password" class="form-control" placeholder="Password" autocomplete="current-password"
							v-model="password" :class="{'is-invalid': login_error}"/>
						<div class="invalid-feedback d-block" v-if="login_error">Invalid username or password</div>
						<button type="submit" class="btn btn-primary">
							<i class="fa fa-right-to-bracket"></i> Login
						</button>
					</form>
					<p class="mt-2">No account yet? <router-link to="/register">Register</router-link></p>
				</div>
				<div class="col-md-6 d-grid gap-2 align-content-start">
					<h5>Login with an external account</h5>
					<a href="api/oauth/github/login" class="btn btn-secondary" v-if="info.github_login">
						<i class="fab fa-github"></i> Login with GitHub
					</a>
					<a href="api/oauth/discord/login" class="btn btn-secondary" v-if="info.discord_login">
						<i class="fab fa-discord"></i> Login with Discord
					</a>
					<a href="api/oauth/cdb/login" class="btn btn-secondary" v-if="info.cdb_login">
						<img src="assets/contentdb.png" height="20" width="20"> Login with ContentDB
					</a>
					<p class="text-muted" v-if="!info.github_login && !info.discord_login && !info.cdb_login">
						No external login providers are configured.
					</p>
				</div>
			</div>
		</div>
		<div class="col-md-4 alert alert-info" v-else>
			You are logged in. <router-link to="/profile">Go to your profile</router-link>
		</div>
	</div>
	`
};
