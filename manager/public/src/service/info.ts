import { reactive } from "vue";
import { get_info } from "../api/info";
import type { Info } from "../types";

const store: Partial<Info> = reactive({});

export const fetch_info = () => get_info().then(i => Object.assign(store, i));
export const get_info_store = () => store;
