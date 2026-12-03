<script setup lang="ts">
import { computed } from "vue";
import { is_logged_in } from "../../service/login";

const logged_in = computed(is_logged_in);
</script>

<template>
	<div class="text-center">
		<img src="../../assets/luanti-hosting-80px.png">
		<h2>Luanti hosting</h2>
		<p class="lead">Host Luanti servers on your own docker nodes.</p>
		<router-link to="/login" class="btn btn-primary" v-if="!logged_in">Login</router-link>
		<router-link to="/servers" class="btn btn-primary" v-else>My servers</router-link>
	</div>
</template>
