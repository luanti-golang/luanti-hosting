import Start from './components/pages/Start.js';
import Login from './components/pages/Login.js';
import Register from './components/pages/Register.js';
import Profile from './components/pages/Profile.js';
import Users from './components/pages/Users.js';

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
	path: "/admin/users", component: Users,
	meta: { requiredRole: "ADMIN" }
}];
