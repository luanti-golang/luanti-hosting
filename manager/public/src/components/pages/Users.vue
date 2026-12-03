<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_users } from "../../api/user";
import { format_time } from "../../util/format";
import type { User } from "../../types";

const users = ref<User[]>([]);
onMounted(async () => users.value = await get_users() ?? []);
</script>

<template>
	<h4><i class="fa fa-users"></i> Users</h4>
	<table class="table table-striped">
		<thead>
			<tr><th>Name</th><th>Type</th><th>Role</th><th>Last login</th></tr>
		</thead>
		<tbody>
			<tr v-for="u in users" :key="u.id">
				<td>{{u.name}}</td>
				<td>{{u.type}}</td>
				<td>{{u.role}}</td>
				<td>{{format_time(u.lastlogin)}}</td>
			</tr>
		</tbody>
	</table>
</template>
