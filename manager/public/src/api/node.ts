import { fetch_json, post_json } from "./fetch";
import type { Node, NodeDetail, NodeInstall, NodeSettings } from "../types";

export const get_nodes = () => fetch_json<Node[]>("api/admin/nodes");
export const get_node = (id: string) => fetch_json<NodeDetail>(`api/admin/nodes/${id}`);
export const create_node = (n: NodeSettings) => post_json<NodeInstall>("api/admin/nodes", n);
export const update_node = (id: string, n: NodeSettings) => post_json<Node>(`api/admin/nodes/${id}`, n);
export const rotate_node_token = (id: string) => post_json<NodeInstall>(`api/admin/nodes/${id}/rotate-token`);
export const disable_node = (id: string) => post_json<Node>(`api/admin/nodes/${id}/disable`);
export const enable_node = (id: string) => post_json<Node>(`api/admin/nodes/${id}/enable`);
// moves the node behind another relay; there is no direct access
export const assign_node_relay = (id: string, relay_id: string) => post_json<Node>(`api/admin/nodes/${id}/relay`, { relay_id });
export const delete_node = (id: string) => fetch_json<void>(`api/admin/nodes/${id}`, { method: "DELETE" });
