<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_all_servers } from "../../api/server";
import type { ServerView } from "../../types";
import ServerTable from "../ServerTable.vue";
import PageHeader from "../PageHeader.vue";

const views = ref<ServerView[]>([]);
const loading = ref(true);
onMounted(async () => {
	try {
		views.value = await get_all_servers() ?? [];
	} finally {
		loading.value = false;
	}
});
</script>

<template>
	<PageHeader title="All servers" icon="fa-list" subtitle="Every user's servers, on all nodes"/>
	<ServerTable :views="views" :show_owner="true" :loading="loading"/>
</template>
