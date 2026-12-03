import { fetch_json } from "./fetch";
import type { User } from "../types";

export const get_profile = () => fetch_json<User>("api/profile");
export const get_users = () => fetch_json<User[]>("api/admin/users");
