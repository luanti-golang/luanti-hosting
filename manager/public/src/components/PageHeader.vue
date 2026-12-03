<script setup lang="ts">
// a page's title row: icon, title, badges (default slot) and buttons (actions slot)
defineProps<{ title: string, icon?: string, subtitle?: string }>();
</script>

<template>
	<header class="lh-page-header">
		<div class="lh-page-title">
			<span class="lh-page-icon" v-if="icon"><i class="fa" :class="icon"></i></span>
			<div>
				<h1 class="h4 mb-0 d-flex align-items-center flex-wrap gap-2">
					{{title}}
					<slot></slot>
				</h1>
				<div class="text-body-secondary small" v-if="subtitle">{{subtitle}}</div>
			</div>
		</div>
		<div class="d-flex flex-wrap gap-2" v-if="$slots.actions">
			<slot name="actions"></slot>
		</div>
	</header>
</template>
