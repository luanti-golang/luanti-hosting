import { post_json } from "./fetch";
import type { RegisterRequest, RegisterResponse } from "../types";

// resolves to the new captcha's id
export const create_captcha = () => fetch("api/captcha").then(r => r.text());
export const register = (req: RegisterRequest) => post_json<RegisterResponse>("api/register", req);
