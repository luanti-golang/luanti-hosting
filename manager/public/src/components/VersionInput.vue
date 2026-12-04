<script setup lang="ts">
// an image tag or digest input with a button that fills in the latest
// version (the manager's own); the button only fills, saving stays explicit
defineProps<{ latest?: string, placeholder?: string }>();
const v = defineModel<string>();
</script>

<template>
	<div class="input-group">
		<input class="form-control" v-model.trim="v" :placeholder="placeholder">
		<button type="button" class="btn btn-outline-secondary" v-if="latest" :disabled="v == latest"
			:title="'Fill in ' + latest + ', the version of this manager'" @click="v = latest">
			<i class="fa fa-arrow-up"></i> Latest
		</button>
	</div>
</template>
