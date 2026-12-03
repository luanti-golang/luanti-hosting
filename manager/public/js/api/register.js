import { post_json } from './fetch.js';

export const create_captcha = () => fetch("api/captcha").then(r => r.text());
export const register = req => post_json("api/register", req);
