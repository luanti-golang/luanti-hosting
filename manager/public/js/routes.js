import Start from './components/pages/Start.js';
import Login from './components/pages/Login.js';
import Register from './components/pages/Register.js';
import Profile from './components/pages/Profile.js';
import Users from './components/pages/Users.js';
import Nodes from './components/pages/Nodes.js';
import NodeCreate from './components/pages/NodeCreate.js';
import NodeDetail from './components/pages/NodeDetail.js';
import Servers from './components/pages/Servers.js';
import ServerCreate from './components/pages/ServerCreate.js';
import ServerDetail from './components/pages/ServerDetail.js';
import AllServers from './components/pages/AllServers.js';

// meta.loggedIn: needs a session; meta.requiredRole: needs that role
export default [{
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
