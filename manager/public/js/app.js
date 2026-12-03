import NavBar from './components/NavBar.js';
import ErrorToast from './components/ErrorToast.js';

export default {
	components: {
		"nav-bar": NavBar,
		"error-toast": ErrorToast
	},
	template: /*html*/`
		<nav-bar/>
		<error-toast/>
		<div class="container">
			<br>
			<router-view></router-view>
		</div>
	`
};
