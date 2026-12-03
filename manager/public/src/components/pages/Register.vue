<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { create_captcha, register as do_register } from "../../api/register";
import { login } from "../../service/login";
import type { RegisterResponse } from "../../types";

const router = useRouter();

const name = ref("");
const password = ref("");
const password2 = ref("");
const captcha_id = ref<string | null>(null);
const captcha_answer = ref("");
const result = ref<Partial<RegisterResponse>>({});

const captcha_src = computed(() => captcha_id.value ? `api/captcha/${captcha_id.value}.png` : null);
const can_register = computed(() =>
	name.value && password.value && password.value == password2.value && captcha_answer.value);

async function update_captcha() {
	captcha_answer.value = "";
	captcha_id.value = await create_captcha();
}

async function register() {
	result.value = await do_register({
		name: name.value,
		password: password.value,
		captcha_id: captcha_id.value ?? "",
		captcha_answer: captcha_answer.value
	}) ?? {};
	if (!result.value.success) {
		// a captcha can be used only once
		update_captcha();
		return;
	}
	await login(name.value, password.value);
	router.push("/profile");
}

onMounted(update_captcha);
</script>

<template>
	<div class="lh-auth">
		<div class="text-center mb-4">
			<img src="../../assets/luanti-hosting-80px.png" height="56" alt="">
			<h1 class="h4 mt-3 mb-1">Create an account</h1>
			<p class="text-body-secondary">Host your own Luanti servers</p>
		</div>
		<div class="card">
			<form @submit.prevent="register" class="card-body p-4 d-grid gap-3">
				<div>
					<label class="form-label" for="reg-username">Username</label>
					<input id="reg-username" type="text" v-model="name" class="form-control" autocomplete="username"
						:class="{'is-invalid': result.error_username_taken || result.error_invalid_username}"/>
					<div class="invalid-feedback" v-if="result.error_username_taken">Username is already taken</div>
					<div class="invalid-feedback" v-if="result.error_invalid_username">
						Allowed characters: a-z, A-Z, 0-9, '_', '.' and '-' (up to 64)
					</div>
				</div>
				<div>
					<label class="form-label" for="reg-password">Password</label>
					<input id="reg-password" type="password" v-model="password" class="form-control" autocomplete="new-password"
						:class="{'is-invalid': result.error_password_too_short}"/>
					<div class="invalid-feedback" v-if="result.error_password_too_short">At least 8 characters</div>
				</div>
				<div>
					<label class="form-label" for="reg-password2">Repeat password</label>
					<input id="reg-password2" type="password" v-model="password2" class="form-control" autocomplete="new-password"
						:class="{'is-invalid': password2 && password != password2}"/>
					<div class="invalid-feedback">The passwords differ</div>
				</div>
				<div>
					<label class="form-label" for="reg-captcha">Captcha</label>
					<div class="d-flex align-items-center gap-2 mb-2">
						<img :src="captcha_src" v-if="captcha_src" class="border rounded" alt="captcha">
						<button type="button" class="btn btn-outline-secondary" @click="update_captcha" title="New captcha">
							<i class="fa fa-rotate"></i>
						</button>
					</div>
					<input id="reg-captcha" type="text" v-model="captcha_answer" class="form-control" placeholder="Answer"
						:class="{'is-invalid': result.error_captcha}"/>
					<div class="invalid-feedback" v-if="result.error_captcha">Wrong captcha answer</div>
				</div>
				<button type="submit" class="btn btn-primary" :disabled="!can_register">
					<i class="fa fa-user-plus"></i> Register
				</button>
			</form>
		</div>
		<p class="text-center text-body-secondary mt-3">
			Already registered? <router-link to="/login">Login</router-link>
		</p>
	</div>
</template>
