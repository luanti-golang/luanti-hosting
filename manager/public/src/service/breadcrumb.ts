import { reactive } from "vue";

// the label of the current page's breadcrumb, for pages of a single record
// (a server's or node's name); cleared on every navigation
const store = reactive({
	label: ""
});

export const set_crumb_label = (label: string) => store.label = label;
export const clear_crumb_label = () => store.label = "";
export const get_crumb_label = () => store.label;
