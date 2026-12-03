<script setup lang="ts">
import { computed } from "vue";
import { is_logged_in } from "../../service/login";

const logged_in = computed(is_logged_in);
</script>

<template>
	<section class="lh-hero">
		<img src="../../assets/luanti-hosting-80px.png" height="80" alt="">
		<h1 class="display-6 mt-3">Luanti <span class="text-primary">hosting</span></h1>
		<p class="lead text-body-secondary mb-4">Host Luanti servers on your own docker nodes.</p>
		<div class="d-flex justify-content-center gap-2" v-if="!logged_in">
			<router-link to="/login" class="btn btn-primary btn-lg">
				<i class="fa fa-right-to-bracket"></i> Login
			</router-link>
			<router-link to="/register" class="btn btn-outline-secondary btn-lg">Register</router-link>
		</div>
		<router-link to="/servers" class="btn btn-primary btn-lg" v-else>
			<i class="fa fa-cubes"></i> My servers
		</router-link>
	</section>
	<div class="row g-3">
		<div class="col-md-4">
			<div class="card lh-feature">
				<i class="fa fa-cubes"></i>
				<h2 class="h6">Servers in a minute</h2>
				<p class="text-body-secondary small mb-0">Pick a name and a version, and get a game address to connect to.</p>
			</div>
		</div>
		<div class="col-md-4">
			<div class="card lh-feature">
				<i class="fa fa-gamepad"></i>
				<h2 class="h6">Managed with mtui</h2>
				<p class="text-body-secondary small mb-0">Install games and mods, and manage players from the browser.</p>
			</div>
		</div>
		<div class="col-md-4">
			<div class="card lh-feature">
				<i class="fa fa-server"></i>
				<h2 class="h6">Docker nodes</h2>
				<p class="text-body-secondary small mb-0">Servers run as containers on docker hosts registered by the admins.</p>
			</div>
		</div>
	</div>
</template>
