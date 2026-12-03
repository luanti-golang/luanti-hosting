<script setup lang="ts">
import NavBar from "./components/NavBar.vue";
import Breadcrumbs from "./components/Breadcrumbs.vue";
import ErrorToast from "./components/ErrorToast.vue";
import { get_info_store } from "./service/info";

const info = get_info_store();
</script>

<template>
	<NavBar/>
	<ErrorToast/>
	<main class="container lh-main">
		<Breadcrumbs/>
		<!-- keyed: moving between two records of one page loads the new one -->
		<router-view :key="$route.fullPath"></router-view>
	</main>
	<footer class="container lh-footer">
		<span><a href="https://www.luanti.org" target="_blank" rel="noopener">Luanti</a> server hosting</span>
		<span v-if="info.version">{{info.version}}</span>
	</footer>
</template>
