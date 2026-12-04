<script setup lang="ts">
// shows a relay's docker-compose.yml once, with a copy button
import { ref } from "vue";

const props = defineProps<{ compose: string }>();
const copied = ref(false);

async function copy() {
	await navigator.clipboard.writeText(props.compose);
	copied.value = true;
}
</script>

<template>
	<div class="card border-info mb-3">
		<div class="card-header"><i class="fa fa-file-code"></i> docker-compose.yml</div>
		<div class="card-body">
			<p class="small text-body-secondary">
				Save this as <code>docker-compose.yml</code> on the relay host and run <code>docker compose up -d</code>.
				The host needs a public address and these ports open: the public UDP range, the tunnel port
				(TCP and UDP) and, with the bundled Traefik, 80 and 443. The registration token in it works once and
				expires in 24 hours; it is not shown again.
			</p>
			<pre class="bg-body p-3 rounded border"><code>{{compose}}</code></pre>
			<button class="btn btn-primary" @click="copy">
				<i class="fa" :class="copied ? 'fa-check' : 'fa-copy'"></i>
				{{ copied ? "Copied" : "Copy" }}
			</button>
		</div>
	</div>
</template>
