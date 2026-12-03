<script setup lang="ts">
import { computed } from "vue";
import type { RelayState } from "../types";

const classes: Record<RelayState, string> = {
	CREATED: "bg-secondary",
	ONLINE: "bg-success",
	OFFLINE: "bg-danger",
	DISABLED: "bg-dark border"
};

const props = defineProps<{ state: RelayState }>();
const cls = computed(() => classes[props.state] || "bg-secondary");
</script>

<template>
	<span class="badge" :class="cls">{{state}}</span>
</template>
