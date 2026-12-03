<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_servers } from "../../api/server";
import type { ServerView } from "../../types";
import ServerTable from "../ServerTable.vue";

const views = ref<ServerView[]>([]);
onMounted(async () => views.value = await get_servers() ?? []);
</script>

<template>
	<div class="d-flex justify-content-between align-items-center">
		<h4><i class="fa fa-cubes"></i> My servers</h4>
		<router-link to="/servers/create" class="btn btn-success">
			<i class="fa fa-plus"></i> Create server
		</router-link>
	</div>
	<ServerTable :views="views"/>
</template>
