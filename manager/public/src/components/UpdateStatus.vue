<script setup lang="ts">
// where an agent's or relay's automatic update stands
import { computed } from "vue";
import type { UpdateState } from "../types";
import { image_version } from "../util/update";

const props = defineProps<{
	image: string; // what it reported running, empty if unknown
	target: string; // the version it should run, empty: updates are off
	state: UpdateState;
	message: string;
}>();

const view = computed(() => {
	if (props.state == "FAILED") {
		return { cls: "bg-danger", icon: "fa-triangle-exclamation", label: "update failed", title: props.message };
	}
	if (props.state == "UPDATING") {
		return { cls: "bg-info", icon: "fa-rotate fa-spin", label: "updating", title: props.message };
	}
	if (!props.target) {
		return { cls: "bg-secondary", icon: "fa-pause", label: "updates off", title: "No version set" };
	}
	if (!props.image) {
		return { cls: "bg-secondary", icon: "fa-question", label: "unknown",
			title: "It has not reported its image: self-updates are off (SELF_UPDATE=false), there is no updater, or its version predates them" };
	}
	if (image_version(props.image) == props.target) {
		return { cls: "bg-success", icon: "fa-check", label: "up to date", title: props.image };
	}
	return { cls: "bg-warning text-dark", icon: "fa-hourglass-half", label: "pending", title: `${props.image} → ${props.target}` };
});
</script>

<template>
	<span class="badge" :class="view.cls" :title="view.title"><i class="fa" :class="view.icon"></i> {{view.label}}</span>
</template>
