<script setup lang="ts">
import { error_store } from "../api/fetch";

const close = () => error_store.message = "";
</script>

<template>
	<div class="toast-container position-fixed top-0 end-0 p-3">
		<div class="toast show" v-if="error_store.message">
			<div class="toast-header text-bg-danger">
				<strong class="me-auto">
					<i class="fa-solid fa-triangle-exclamation"></i>
					Error <span v-if="error_store.status">{{error_store.status}}</span>
				</strong>
				<button type="button" class="btn-close" @click="close"></button>
			</div>
			<div class="toast-body">
				{{error_store.message}}
				<div class="text-muted small">{{error_store.url}}</div>
			</div>
		</div>
	</div>
</template>
