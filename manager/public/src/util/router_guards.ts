import type { Router } from "vue-router";
import { has_role, is_logged_in } from "../service/login";
import { clear_crumb_label } from "../service/breadcrumb";

export default function(router: Router) {
	router.beforeEach(to => {
		if (to.meta.loggedIn && !is_logged_in()) {
			return { path: "/login" };
		}
		if (to.meta.requiredRole && !has_role(to.meta.requiredRole)) {
			return { path: is_logged_in() ? "/" : "/login" };
		}
	});
	router.afterEach((to, from) => {
		if (to.fullPath != from.fullPath) {
			clear_crumb_label();
		}
	});
}
