import { fetch_json } from "./fetch";
import type { Claims, LoginRequest } from "../types";

export const get_claims = () => fetch_json<Claims>("api/login");

// resolves to the claims, or null for wrong credentials
export const login = (req: LoginRequest): Promise<Claims | null> => fetch("api/login", {
	method: "POST",
	headers: { "Content-Type": "application/json" },
	body: JSON.stringify(req)
}).then(r => r.ok ? r.json() : null);

export const logout = () => fetch_json<void>("api/login", { method: "DELETE" });
