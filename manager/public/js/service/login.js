import { get_claims, login as api_login, logout as api_logout } from '../api/login.js';

const store = Vue.reactive({
	claims: null
});

export const check_login = () => get_claims().then(c => store.claims = c);

// resolves to true on success
export const login = (username, password) => api_login({ username, password })
	.then(c => {
		store.claims = c;
		return !!c;
	});

export const logout = () => api_logout().then(() => store.claims = null);

export const get_claims_store = () => store.claims;
export const is_logged_in = () => !!store.claims;
export const has_role = role => !!store.claims && store.claims.role == role;
