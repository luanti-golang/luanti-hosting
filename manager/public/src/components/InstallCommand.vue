<script setup lang="ts">
// shows a node's install command once, with a copy button
import { ref } from "vue";

const props = defineProps<{ command: string }>();
const copied = ref(false);

async function copy() {
	await navigator.clipboard.writeText(props.command);
	copied.value = true;
}
</script>

<template>
	<div class="card border-info mb-3">
		<div class="card-header"><i class="fa fa-terminal"></i> Install command</div>
		<div class="card-body">
			<p class="small text-body-secondary">
				Run this on the node to install the agent. The registration token in it works once
				and expires in 24 hours; it is not shown again.
			</p>
			<pre class="bg-body p-3 rounded border"><code>{{command}}</code></pre>
			<button class="btn btn-primary" @click="copy">
				<i class="fa" :class="copied ? 'fa-check' : 'fa-copy'"></i>
				{{ copied ? "Copied" : "Copy" }}
			</button>
		</div>
	</div>
</template>
