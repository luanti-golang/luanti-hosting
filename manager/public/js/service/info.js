import { get_info } from '../api/info.js';

const store = Vue.reactive({});

export const fetch_info = () => get_info().then(i => Object.assign(store, i));
export const get_info_store = () => store;
