const classes = {
	CREATED: "bg-secondary",
	PROVISIONING: "bg-info text-dark",
	SETUP: "bg-warning text-dark",
	RUNNING: "bg-success",
	ERROR: "bg-danger",
	REMOVING: "bg-dark border",
	REMOVED: "bg-dark border"
};

export default {
	props: ["state"],
	computed: {
		cls: function() { return classes[this.state] || "bg-secondary"; }
	},
	template: /*html*/`<span class="badge" :class="cls">{{state}}</span>`
};
