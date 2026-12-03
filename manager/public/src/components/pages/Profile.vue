<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_profile } from "../../api/user";
import { format_time } from "../../util/format";
import type { User } from "../../types";
import PageHeader from "../PageHeader.vue";

const user = ref<User | null>(null);
onMounted(async () => user.value = await get_profile());
</script>

<template>
	<template v-if="user">
		<PageHeader :title="user.name" icon="fa-user" subtitle="Your account">
			<span class="badge text-bg-warning fs-6" v-if="user.role == 'ADMIN'">admin</span>
		</PageHeader>
		<div class="row">
			<div class="col-lg-6">
				<div class="card">
					<div class="card-header">Account</div>
					<table class="table lh-kv">
						<tbody>
							<tr><th>Account type</th><td>{{user.type}}</td></tr>
							<tr><th>Role</th><td>{{user.role}}</td></tr>
							<tr><th>Created</th><td>{{format_time(user.created)}}</td></tr>
							<tr><th>Last login</th><td>{{format_time(user.lastlogin)}}</td></tr>
						</tbody>
					</table>
				</div>
			</div>
		</div>
	</template>
</template>
