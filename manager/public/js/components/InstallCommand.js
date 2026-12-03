// shows a node's install command once, with a copy button
export default {
	props: ["command", "expires"],
	data: () => ({ copied: false }),
	methods: {
		copy: async function() {
			await navigator.clipboard.writeText(this.command);
			this.copied = true;
		}
	},
	template: /*html*/`
	<div class="alert alert-info">
		<p>
			Run this on the node to install the agent. The registration token in it works once
			and expires in 24 hours; it is not shown again.
		</p>
		<pre class="bg-body p-2 rounded border"><code>{{command}}</code></pre>
		<button class="btn btn-primary" v-on:click="copy">
			<i class="fa" :class="copied ? 'fa-check' : 'fa-copy'"></i>
			{{ copied ? "Copied" : "Copy" }}
		</button>
	</div>
	`
};
