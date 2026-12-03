<script setup lang="ts">
import { computed } from "vue";
import type { ServerState } from "../types";

const classes: Record<ServerState, string> = {
	CREATED: "bg-secondary",
	PROVISIONING: "bg-info text-dark",
	SETUP: "bg-warning text-dark",
	RUNNING: "bg-success",
	ERROR: "bg-danger",
	REMOVING: "bg-dark border",
	REMOVED: "bg-dark border"
};

const props = defineProps<{ state: ServerState }>();
const cls = computed(() => classes[props.state] || "bg-secondary");
</script>

<template>
	<span class="badge" :class="cls">{{state}}</span>
</template>
