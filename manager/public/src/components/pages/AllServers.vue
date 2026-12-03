<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_all_servers } from "../../api/server";
import type { ServerView } from "../../types";
import ServerTable from "../ServerTable.vue";

const views = ref<ServerView[]>([]);
onMounted(async () => views.value = await get_all_servers() ?? []);
</script>

<template>
	<h4><i class="fa fa-cubes"></i> All servers</h4>
	<ServerTable :views="views" :show_owner="true"/>
</template>
