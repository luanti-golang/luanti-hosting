<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_servers } from "../../api/server";
import type { ServerView } from "../../types";
import ServerTable from "../ServerTable.vue";
import PageHeader from "../PageHeader.vue";

const views = ref<ServerView[]>([]);
const loading = ref(true);
onMounted(async () => {
	try {
		views.value = await get_servers() ?? [];
	} finally {
		loading.value = false;
	}
});
</script>

<template>
	<PageHeader title="My servers" icon="fa-cubes" subtitle="Your Luanti servers and their state">
		<template #actions>
			<router-link to="/servers/create" class="btn btn-primary">
				<i class="fa fa-plus"></i> Create server
			</router-link>
		</template>
	</PageHeader>
	<ServerTable :views="views" :loading="loading"/>
</template>
