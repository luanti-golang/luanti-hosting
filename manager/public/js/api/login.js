import { fetch_json } from './fetch.js';

export const get_claims = () => fetch_json("api/login");

// resolves to the claims, or null for wrong credentials
export const login = req => fetch("api/login", {
	method: "POST",
	headers: { "Content-Type": "application/json" },
	body: JSON.stringify(req)
}).then(r => r.ok ? r.json() : null);

export const logout = () => fetch_json("api/login", { method: "DELETE" });
