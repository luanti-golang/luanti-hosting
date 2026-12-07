import { fetch_json, post_json } from "./fetch";
import type { MtuiLogin, NodeChoice, ServerCreate, ServerUpdate, ServerView } from "../types";

export const get_node_choices = () => fetch_json<NodeChoice[]>("api/nodes");
export const get_servers = () => fetch_json<ServerView[]>("api/servers");
export const get_server = (id: string) => fetch_json<ServerView>(`api/servers/${id}`);
export const create_server = (s: ServerCreate) => post_json<ServerView>("api/servers", s);
export const update_server = (id: string, s: ServerUpdate) => post_json<ServerView>(`api/servers/${id}`, s);
export const delete_server = (id: string, purge: boolean) =>
	fetch_json<ServerView>(`api/servers/${id}?purge=${purge ? "true" : "false"}`, { method: "DELETE" });

export const mtui_login = (id: string) => post_json<MtuiLogin>(`api/servers/${id}/mtui-login`);

export const get_all_servers = () => fetch_json<ServerView[]>("api/admin/servers");
export const forget_server = (id: string) => fetch_json<void>(`api/admin/servers/${id}`, { method: "DELETE" });
