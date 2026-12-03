<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_users } from "../../api/user";
import { format_time } from "../../util/format";
import type { User } from "../../types";
import PageHeader from "../PageHeader.vue";

const users = ref<User[]>([]);
onMounted(async () => users.value = await get_users() ?? []);
</script>

<template>
	<PageHeader title="Users" icon="fa-users" :subtitle="users.length + ' registered'"/>
	<div class="card">
		<div class="table-responsive">
			<table class="table table-hover">
				<thead>
					<tr><th>Name</th><th>Type</th><th>Role</th><th>Last login</th></tr>
				</thead>
				<tbody>
					<tr v-for="u in users" :key="u.id">
						<td class="fw-medium">{{u.name}}</td>
						<td><span class="badge text-bg-secondary">{{u.type}}</span></td>
						<td>
							<span class="badge text-bg-warning" v-if="u.role == 'ADMIN'">ADMIN</span>
							<span class="text-body-secondary" v-else>{{u.role}}</span>
						</td>
						<td>{{format_time(u.lastlogin)}}</td>
					</tr>
					<tr v-if="users.length == 0"><td colspan="4" class="lh-empty">No users.</td></tr>
				</tbody>
			</table>
		</div>
	</div>
</template>
