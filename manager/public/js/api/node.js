import { fetch_json, post_json } from './fetch.js';

export const get_nodes = () => fetch_json("api/admin/nodes");
export const get_node = id => fetch_json(`api/admin/nodes/${id}`);
export const create_node = n => post_json("api/admin/nodes", n);
export const update_node = (id, n) => post_json(`api/admin/nodes/${id}`, n);
export const rotate_node_token = id => post_json(`api/admin/nodes/${id}/rotate-token`);
export const disable_node = id => post_json(`api/admin/nodes/${id}/disable`);
export const enable_node = id => post_json(`api/admin/nodes/${id}/enable`);
export const delete_node = id => fetch_json(`api/admin/nodes/${id}`, { method: "DELETE" });
