<script setup lang="ts">
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { login as do_login, is_logged_in } from "../../service/login";
import { get_info_store } from "../../service/info";

const router = useRouter();
const info = get_info_store();
const logged_in = computed(is_logged_in);

const username = ref("");
const password = ref("");
const login_error = ref(false);

async function login() {
	const ok = await do_login(username.value, password.value);
	login_error.value = !ok;
	if (ok) {
		router.push("/profile");
	}
}
</script>

<template>
	<div class="row justify-content-center">
		<div class="col-md-8 card p-4" v-if="!logged_in">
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
						<img src="../../assets/contentdb.png" height="20" width="20"> Login with ContentDB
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
</template>
