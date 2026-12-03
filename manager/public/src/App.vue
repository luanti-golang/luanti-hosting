<script setup lang="ts">
import NavBar from "./components/NavBar.vue";
import ErrorToast from "./components/ErrorToast.vue";
</script>

<template>
	<NavBar/>
	<ErrorToast/>
	<div class="container">
		<br>
		<router-view></router-view>
	</div>
</template>
