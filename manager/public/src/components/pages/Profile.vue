<script setup lang="ts">
import { onMounted, ref } from "vue";
import { get_profile } from "../../api/user";
import { format_time } from "../../util/format";
import type { User } from "../../types";

const user = ref<User | null>(null);
onMounted(async () => user.value = await get_profile());
</script>

<template>
	<div class="card p-4" v-if="user">
		<h4><i class="fa fa-user"></i> {{user.name}}</h4>
		<table class="table">
			<tbody>
				<tr><th>Account type</th><td>{{user.type}}</td></tr>
				<tr><th>Role</th><td>{{user.role}}</td></tr>
				<tr><th>Created</th><td>{{format_time(user.created)}}</td></tr>
				<tr><th>Last login</th><td>{{format_time(user.lastlogin)}}</td></tr>
			</tbody>
		</table>
	</div>
</template>
