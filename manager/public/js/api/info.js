import { fetch_json } from './fetch.js';

export const get_info = () => fetch_json("api/info");
