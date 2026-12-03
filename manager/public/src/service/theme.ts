import { reactive } from "vue";

// the theme the user picked; "auto" follows the operating system
export type ThemePref = "light" | "dark" | "auto";
export type Theme = "light" | "dark";

// same key and logic as the inline script in index.html, which sets the
// theme before the first paint
const storage_key = "theme";
const media = window.matchMedia("(prefers-color-scheme: dark)");

function read_pref(): ThemePref {
	const v = localStorage.getItem(storage_key);
	return v == "light" || v == "dark" ? v : "auto";
}

const store = reactive({
	pref: read_pref()
});

const resolve = (pref: ThemePref): Theme => pref == "auto" ? (media.matches ? "dark" : "light") : pref;

function apply() {
	document.documentElement.dataset.bsTheme = resolve(store.pref);
}

export function set_theme_pref(pref: ThemePref) {
	store.pref = pref;
	if (pref == "auto") {
		localStorage.removeItem(storage_key);
	} else {
		localStorage.setItem(storage_key, pref);
	}
	apply();
}

export const get_theme_pref = () => store.pref;

export function init_theme() {
	apply();
	media.addEventListener("change", () => store.pref == "auto" && apply());
	// another tab changed it
	window.addEventListener("storage", e => {
		if (e.key == storage_key) {
			store.pref = read_pref();
			apply();
		}
	});
}
