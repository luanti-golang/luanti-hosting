import type { RouteRecordRaw } from "vue-router";
import type { UserRole } from "./types";
import Start from "./components/pages/Start.vue";
import Login from "./components/pages/Login.vue";
import Register from "./components/pages/Register.vue";
import Profile from "./components/pages/Profile.vue";
import Users from "./components/pages/Users.vue";
import Nodes from "./components/pages/Nodes.vue";
import NodeCreate from "./components/pages/NodeCreate.vue";
import NodeDetail from "./components/pages/NodeDetail.vue";
import Servers from "./components/pages/Servers.vue";
import ServerCreate from "./components/pages/ServerCreate.vue";
import ServerDetail from "./components/pages/ServerDetail.vue";
import AllServers from "./components/pages/AllServers.vue";

declare module "vue-router" {
	interface RouteMeta {
		// needs a session
		loggedIn?: boolean;
		// needs that role
		requiredRole?: UserRole;
	}
}

const routes: RouteRecordRaw[] = [{
	path: "/", component: Start
}, {
	path: "/login", component: Login
}, {
	path: "/register", component: Register
}, {
	path: "/profile", component: Profile,
	meta: { loggedIn: true }
}, {
	path: "/servers", component: Servers,
	meta: { loggedIn: true }
}, {
	path: "/servers/create", component: ServerCreate,
	meta: { loggedIn: true }
}, {
	path: "/servers/:id", component: ServerDetail, props: true,
	meta: { loggedIn: true }
}, {
	path: "/admin/servers", component: AllServers,
	meta: { requiredRole: "ADMIN" }
}, {
	path: "/admin/users", component: Users,
	meta: { requiredRole: "ADMIN" }
}, {
	path: "/admin/nodes", component: Nodes,
	meta: { requiredRole: "ADMIN" }
}, {
	path: "/admin/nodes/create", component: NodeCreate,
	meta: { requiredRole: "ADMIN" }
}, {
	path: "/admin/nodes/:id", component: NodeDetail, props: true,
	meta: { requiredRole: "ADMIN" }
}];

export default routes;
