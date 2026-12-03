import { reactive } from "vue";
import type { ErrorResponse } from "../types";

// error shown by the ErrorToast component
export const error_store = reactive({
	message: "",
	url: "",
	status: 0
});

const json_headers = { "Content-Type": "application/json" };

// fetch json, resolving to null for 401 and 204, and reporting other errors in the toast
export const fetch_json = <T>(url: string, opts: RequestInit = {}): Promise<T | null> => fetch(url, opts).then(async r => {
	if (r.status == 401) {
		return null;
	}
	if (!r.ok) {
		const err: ErrorResponse = await r.json().catch(() => ({ success: false, code: r.status, message: r.statusText }));
		error_store.message = err.message;
		error_store.url = url;
		error_store.status = r.status;
		return Promise.reject(err);
	}
	return r.status == 204 ? null : r.json() as Promise<T>;
});

export const post_json = <T>(url: string, body?: unknown): Promise<T | null> => fetch_json<T>(url, {
	method: "POST",
	headers: json_headers,
	body: JSON.stringify(body)
});
