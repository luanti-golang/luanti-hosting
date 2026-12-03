import type { Router } from "vue-router";
import { has_role, is_logged_in } from "../service/login";

export default function(router: Router) {
	router.beforeEach(to => {
		if (to.meta.loggedIn && !is_logged_in()) {
			return { path: "/login" };
		}
		if (to.meta.requiredRole && !has_role(to.meta.requiredRole)) {
			return { path: is_logged_in() ? "/" : "/login" };
		}
	});
}
