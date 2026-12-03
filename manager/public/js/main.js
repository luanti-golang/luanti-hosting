import App from './app.js';
import routes from './routes.js';
import { check_login } from './service/login.js';
import { fetch_info } from './service/info.js';
import router_guards from './util/router_guards.js';

async function start() {
	await Promise.all([fetch_info(), check_login()]);

	const router = VueRouter.createRouter({
		history: VueRouter.createWebHashHistory(),
		routes: routes
	});
	router_guards(router);

	const app = Vue.createApp(App);
	app.use(router);
	app.mount("#app");
}

start().catch(e => console.error(e));
