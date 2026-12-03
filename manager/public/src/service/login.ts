import { reactive } from "vue";
import { get_claims, login as api_login, logout as api_logout } from "../api/login";
import type { Claims, UserRole } from "../types";

const store = reactive({
	claims: null as Claims | null
});

export const check_login = () => get_claims().then(c => store.claims = c);

// resolves to true on success
export const login = (username: string, password: string) => api_login({ username, password })
	.then(c => {
		store.claims = c;
		return !!c;
	});

export const logout = () => api_logout().then(() => store.claims = null);

export const get_claims_store = () => store.claims;
export const is_logged_in = () => !!store.claims;
export const has_role = (role: UserRole) => !!store.claims && store.claims.role == role;
