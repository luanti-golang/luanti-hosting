import { fetch_json } from './fetch.js';

export const get_profile = () => fetch_json("api/profile");
export const get_users = () => fetch_json("api/admin/users");
