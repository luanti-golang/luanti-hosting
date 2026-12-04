import { fetch_json, post_json } from "./fetch";
import type { ComposeOptions, Relay, RelayDetail, RelayInstall, RelaySettings, RelaySummary } from "../types";

export const get_relays = () => fetch_json<RelaySummary[]>("api/admin/relays");
export const get_relay = (id: string) => fetch_json<RelayDetail>(`api/admin/relays/${id}`);
export const create_relay = (r: RelaySettings) => post_json<RelayInstall>("api/admin/relays", r);
export const update_relay = (id: string, r: RelaySettings) => post_json<Relay>(`api/admin/relays/${id}`, r);
export const rotate_relay_token = (id: string, opts: ComposeOptions) =>
	post_json<RelayInstall>(`api/admin/relays/${id}/rotate-token`, opts);
export const disable_relay = (id: string) => post_json<Relay>(`api/admin/relays/${id}/disable`);
export const enable_relay = (id: string) => post_json<Relay>(`api/admin/relays/${id}/enable`);
export const delete_relay = (id: string) => fetch_json<void>(`api/admin/relays/${id}`, { method: "DELETE" });
