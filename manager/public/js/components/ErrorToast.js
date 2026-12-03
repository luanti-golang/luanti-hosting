import { error_store } from '../api/fetch.js';

export default {
	data: () => error_store,
	methods: {
		close: function() {
			this.message = "";
		}
	},
	template: /*html*/`
	<div class="toast-container position-fixed top-0 end-0 p-3">
		<div class="toast show" v-if="message">
			<div class="toast-header text-bg-danger">
				<strong class="me-auto">
					<i class="fa-solid fa-triangle-exclamation"></i>
					Error <span v-if="status">{{status}}</span>
				</strong>
				<button type="button" class="btn-close" v-on:click="close"></button>
			</div>
			<div class="toast-body">
				{{message}}
				<div class="text-muted small">{{url}}</div>
			</div>
		</div>
	</div>
	`
};
