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
import Relays from "./components/pages/Relays.vue";
import RelayCreate from "./components/pages/RelayCreate.vue";
import RelayDetail from "./components/pages/RelayDetail.vue";
import Servers from "./components/pages/Servers.vue";
import ServerCreate from "./components/pages/ServerCreate.vue";
import ServerDetail from "./components/pages/ServerDetail.vue";
import AllServers from "./components/pages/AllServers.vue";
import Updates from "./components/pages/Updates.vue";

declare module "vue-router" {
	interface RouteMeta {
		// needs a session
		loggedIn?: boolean;
		// needs that role
		requiredRole?: UserRole;
		// breadcrumb label; pages of a single record set theirs with set_crumb_label
		title?: string;
		// font awesome icon of the breadcrumb
		icon?: string;
		// name of the route one level up in the breadcrumbs
		parent?: string;
	}
}

const routes: RouteRecordRaw[] = [{
	path: "/", name: "home", component: Start,
	meta: { title: "Home", icon: "fa-house" }
}, {
	path: "/login", name: "login", component: Login,
	meta: { title: "Login", parent: "home" }
}, {
	path: "/register", name: "register", component: Register,
	meta: { title: "Register", parent: "home" }
}, {
	path: "/profile", name: "profile", component: Profile,
	meta: { loggedIn: true, title: "Profile", parent: "home" }
}, {
	path: "/servers", name: "servers", component: Servers,
	meta: { loggedIn: true, title: "My servers", icon: "fa-cubes", parent: "home" }
}, {
	path: "/servers/create", name: "server-create", component: ServerCreate,
	meta: { loggedIn: true, title: "Create", parent: "servers" }
}, {
	path: "/servers/:id", name: "server", component: ServerDetail, props: true,
	meta: { loggedIn: true, title: "Server", parent: "servers" }
}, {
	// a breadcrumb group, without a page of its own
	path: "/admin", name: "admin", redirect: "/admin/nodes",
	meta: { title: "Admin", icon: "fa-screwdriver-wrench", parent: "home" }
}, {
	path: "/admin/servers", name: "admin-servers", component: AllServers,
	meta: { requiredRole: "ADMIN", title: "All servers", parent: "admin" }
}, {
	path: "/admin/users", name: "admin-users", component: Users,
	meta: { requiredRole: "ADMIN", title: "Users", parent: "admin" }
}, {
	path: "/admin/nodes", name: "admin-nodes", component: Nodes,
	meta: { requiredRole: "ADMIN", title: "Nodes", parent: "admin" }
}, {
	path: "/admin/nodes/create", name: "admin-node-create", component: NodeCreate,
	meta: { requiredRole: "ADMIN", title: "Create", parent: "admin-nodes" }
}, {
	path: "/admin/nodes/:id", name: "admin-node", component: NodeDetail, props: true,
	meta: { requiredRole: "ADMIN", title: "Node", parent: "admin-nodes" }
}, {
	path: "/admin/relays", name: "admin-relays", component: Relays,
	meta: { requiredRole: "ADMIN", title: "Relays", parent: "admin" }
}, {
	path: "/admin/relays/create", name: "admin-relay-create", component: RelayCreate,
	meta: { requiredRole: "ADMIN", title: "Create", parent: "admin-relays" }
}, {
	path: "/admin/relays/:id", name: "admin-relay", component: RelayDetail, props: true,
	meta: { requiredRole: "ADMIN", title: "Relay", parent: "admin-relays" }
}, {
	path: "/admin/updates", name: "admin-updates", component: Updates,
	meta: { requiredRole: "ADMIN", title: "Updates", parent: "admin" }
}];

export default routes;
