import "bootstrap/dist/css/bootstrap.min.css";
import "@fortawesome/fontawesome-free/css/all.min.css";
import "./style.css";

import { createApp } from "vue";
import { createRouter, createWebHashHistory } from "vue-router";
import App from "./App.vue";
import routes from "./routes";
import { check_login } from "./service/login";
import { fetch_info } from "./service/info";
import router_guards from "./util/router_guards";
import { init_theme } from "./service/theme";

init_theme();

async function start() {
	await Promise.all([fetch_info(), check_login()]);

	const router = createRouter({
		history: createWebHashHistory(),
		routes
	});
	router_guards(router);

	const app = createApp(App);
	app.use(router);
	app.mount("#app");
}

start().catch(e => console.error(e));
