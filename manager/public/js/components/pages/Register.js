import { create_captcha, register } from '../../api/register.js';
import { login } from '../../service/login.js';

export default {
	data: () => ({
		name: "",
		password: "",
		password2: "",
		captcha_id: null,
		captcha_answer: "",
		result: {}
	}),
	mounted: function() {
		this.update_captcha();
	},
	computed: {
		captcha_src: function() {
			return this.captcha_id ? `api/captcha/${this.captcha_id}.png` : null;
		},
		can_register: function() {
			return this.name && this.password && this.password == this.password2 && this.captcha_answer;
		}
	},
	methods: {
		update_captcha: async function() {
			this.captcha_answer = "";
			this.captcha_id = await create_captcha();
		},
		register: async function() {
			this.result = await register({
				name: this.name,
				password: this.password,
				captcha_id: this.captcha_id,
				captcha_answer: this.captcha_answer
			});
			if (!this.result.success) {
				// a captcha can be used only once
				this.update_captcha();
				return;
			}
			await login(this.name, this.password);
			this.$router.push("/profile");
		}
	},
	template: /*html*/`
	<div class="row justify-content-center">
		<div class="col-md-4 card p-4">
			<h5>Register a new account</h5>
			<form @submit.prevent="register" class="d-grid gap-2">
				<input type="text" v-model="name" class="form-control" placeholder="Username" autocomplete="username"
					:class="{'is-invalid': result.error_username_taken || result.error_invalid_username}"/>
				<div class="invalid-feedback" v-if="result.error_username_taken">Username is already taken</div>
				<div class="invalid-feedback" v-if="result.error_invalid_username">
					Allowed characters: a-z, A-Z, 0-9, '_', '.' and '-' (up to 64)
				</div>
				<input type="password" v-model="password" class="form-control" placeholder="Password" autocomplete="new-password"
					:class="{'is-invalid': result.error_password_too_short}"/>
				<div class="invalid-feedback" v-if="result.error_password_too_short">At least 8 characters</div>
				<input type="password" v-model="password2" class="form-control" placeholder="Repeat password" autocomplete="new-password"
					:class="{'is-invalid': password2 && password != password2}"/>
				<div class="d-flex align-items-center gap-2">
					<img :src="captcha_src" v-if="captcha_src" class="border rounded">
					<button type="button" class="btn btn-outline-secondary" v-on:click="update_captcha" title="New captcha">
						<i class="fa fa-rotate"></i>
					</button>
				</div>
				<input type="text" v-model="captcha_answer" class="form-control" placeholder="Captcha answer"
					:class="{'is-invalid': result.error_captcha}"/>
				<div class="invalid-feedback" v-if="result.error_captcha">Wrong captcha answer</div>
				<button type="submit" class="btn btn-primary" :disabled="!can_register">
					<i class="fa fa-user-plus"></i> Register
				</button>
			</form>
		</div>
	</div>
	`
};
