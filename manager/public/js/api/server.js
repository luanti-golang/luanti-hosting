import { fetch_json, post_json } from './fetch.js';

export const get_node_choices = () => fetch_json("api/nodes");
export const get_servers = () => fetch_json("api/servers");
export const get_server = id => fetch_json(`api/servers/${id}`);
export const create_server = s => post_json("api/servers", s);
export const update_server = (id, s) => post_json(`api/servers/${id}`, s);
export const delete_server = (id, purge) => fetch_json(`api/servers/${id}?purge=${purge ? "true" : "false"}`, { method: "DELETE" });

export const get_all_servers = () => fetch_json("api/admin/servers");
export const forget_server = id => fetch_json(`api/admin/servers/${id}`, { method: "DELETE" });
