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
	<div class="lh-auth" v-if="!logged_in">
		<div class="text-center mb-4">
			<img src="../../assets/luanti-hosting-80px.png" height="56" alt="">
			<h1 class="h4 mt-3 mb-1">Welcome back</h1>
			<p class="text-body-secondary">Log in to manage your servers</p>
		</div>
		<div class="card">
			<div class="card-body p-4 d-grid gap-3">
				<form @submit.prevent="login" class="d-grid gap-3">
					<div>
						<label class="form-label" for="login-username">Username</label>
						<input id="login-username" type="text" class="form-control" autocomplete="username"
							v-model="username" :class="{'is-invalid': login_error}"/>
					</div>
					<div>
						<label class="form-label" for="login-password">Password</label>
						<input id="login-password" type="password" class="form-control" autocomplete="current-password"
							v-model="password" :class="{'is-invalid': login_error}"/>
						<div class="invalid-feedback d-block" v-if="login_error">Invalid username or password</div>
					</div>
					<button type="submit" class="btn btn-primary">
						<i class="fa fa-right-to-bracket"></i> Login
					</button>
				</form>
				<template v-if="info.github_login || info.discord_login || info.cdb_login">
					<div class="lh-divider">or</div>
					<a href="api/oauth/github/login" class="btn btn-outline-secondary" v-if="info.github_login">
						<i class="fab fa-github"></i> Continue with GitHub
					</a>
					<a href="api/oauth/discord/login" class="btn btn-outline-secondary" v-if="info.discord_login">
						<i class="fab fa-discord"></i> Continue with Discord
					</a>
					<a href="api/oauth/cdb/login" class="btn btn-outline-secondary" v-if="info.cdb_login">
						<img src="../../assets/contentdb.png" height="18" width="18" alt=""> Continue with ContentDB
					</a>
				</template>
			</div>
		</div>
		<p class="text-center text-body-secondary mt-3">
			No account yet? <router-link to="/register">Register</router-link>
		</p>
	</div>
	<div class="lh-auth alert alert-info" v-else>
		<i class="fa fa-circle-check"></i> You are logged in. <router-link to="/profile">Go to your profile</router-link>
	</div>
</template>
