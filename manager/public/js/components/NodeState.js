const classes = {
	CREATED: "bg-secondary",
	ONLINE: "bg-success",
	OFFLINE: "bg-danger",
	DISABLED: "bg-dark border"
};

export default {
	props: ["state"],
	computed: {
		cls: function() { return classes[this.state] || "bg-secondary"; }
	},
	template: /*html*/`<span class="badge" :class="cls">{{state}}</span>`
};
