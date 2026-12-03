// error shown by the ErrorToast component
export const error_store = Vue.reactive({
	message: "",
	url: "",
	status: 0
});

const json_headers = { "Content-Type": "application/json" };

// fetch json, resolving to null for 401 and reporting other errors in the toast
export const fetch_json = (url, opts = {}) => fetch(url, opts).then(async r => {
	if (r.status == 401) {
		return null;
	}
	if (!r.ok) {
		const err = await r.json().catch(() => ({ message: r.statusText }));
		error_store.message = err.message;
		error_store.url = url;
		error_store.status = r.status;
		return Promise.reject(err);
	}
	return r.status == 204 ? null : r.json();
});

export const post_json = (url, body) => fetch_json(url, {
	method: "POST",
	headers: json_headers,
	body: JSON.stringify(body)
});
