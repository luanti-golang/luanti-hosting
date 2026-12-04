<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { get_servers } from "../../api/server";
import type { ServerView } from "../../types";
import ServerTable from "../ServerTable.vue";
import PageHeader from "../PageHeader.vue";
import { get_info_store } from "../../service/info";
import { has_role } from "../../service/login";

const info = get_info_store();
const can_create = computed(() => !info.server_create_admin_only || has_role("ADMIN"));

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
			<router-link to="/servers/create" class="btn btn-primary" v-if="can_create">
				<i class="fa fa-plus"></i> Create server
			</router-link>
		</template>
	</PageHeader>
	<ServerTable :views="views" :loading="loading"/>
</template>
