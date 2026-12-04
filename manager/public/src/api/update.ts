import { fetch_json, post_json } from "./fetch";
import type { UpdateSettings } from "../types";

export const get_update_settings = () => fetch_json<UpdateSettings>("api/admin/updates");
export const set_update_settings = (s: UpdateSettings) => post_json<UpdateSettings>("api/admin/updates", s);
