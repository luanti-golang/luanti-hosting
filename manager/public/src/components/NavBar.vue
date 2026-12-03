<script setup lang="ts">
// bootstrap's javascript is not loaded: the collapse and the dropdowns are driven here
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { logout as do_logout, get_claims_store, is_logged_in, has_role } from "../service/login";

type Menu = "admin" | "user" | null;

const route = useRoute();
const router = useRouter();
const logged_in = computed(is_logged_in);
const claims = computed(get_claims_store);
const is_admin = computed(() => has_role("ADMIN"));
const initial = computed(() => claims.value ? claims.value.name.charAt(0).toUpperCase() : "");
const admin_active = computed(() => route.path.startsWith("/admin"));

const nav = ref<HTMLElement | null>(null);
const collapsed = ref(true);
const menu = ref<Menu>(null);

const toggle_menu = (m: Menu) => menu.value = menu.value == m ? null : m;

function close() {
	menu.value = null;
	collapsed.value = true;
}

function on_document_click(e: MouseEvent) {
	if (nav.value && !nav.value.contains(e.target as Node)) {
		close();
	}
}

function on_key(e: KeyboardEvent) {
	if (e.key == "Escape") {
		close();
	}
}

watch(() => route.fullPath, close);
onMounted(() => {
	document.addEventListener("click", on_document_click);
	document.addEventListener("keydown", on_key);
});
onUnmounted(() => {
	document.removeEventListener("click", on_document_click);
	document.removeEventListener("keydown", on_key);
});

async function logout() {
	close();
	await do_logout();
	router.push("/login");
}
</script>

<template>
	<nav class="navbar navbar-expand-md lh-navbar sticky-top" ref="nav">
		<div class="container">
			<router-link to="/" class="navbar-brand lh-brand">
				<img src="../assets/luanti-hosting-80px.png" height="30" alt="">
				<span>Luanti <span class="lh-brand-accent">hosting</span></span>
			</router-link>
			<button class="navbar-toggler" type="button" aria-label="Toggle navigation"
				:aria-expanded="!collapsed" @click="collapsed = !collapsed">
				<i class="fa" :class="collapsed ? 'fa-bars' : 'fa-xmark'"></i>
			</button>
			<div class="navbar-collapse collapse" :class="{show: !collapsed}">
				<ul class="navbar-nav me-auto">
					<li class="nav-item" v-if="logged_in">
						<router-link to="/servers" class="nav-link" active-class="active">
							<i class="fa fa-cubes fa-fw"></i> My servers
						</router-link>
					</li>
					<li class="nav-item dropdown" v-if="is_admin">
						<button class="nav-link dropdown-toggle" :class="{active: admin_active}" type="button"
							:aria-expanded="menu == 'admin'" @click="toggle_menu('admin')">
							<i class="fa fa-screwdriver-wrench fa-fw"></i> Admin
						</button>
						<ul class="dropdown-menu" :class="{show: menu == 'admin'}">
							<li>
								<router-link to="/admin/nodes" class="dropdown-item" active-class="active">
									<i class="fa fa-server fa-fw"></i> Nodes
								</router-link>
							</li>
							<li>
								<router-link to="/admin/servers" class="dropdown-item" active-class="active">
									<i class="fa fa-list fa-fw"></i> All servers
								</router-link>
							</li>
							<li>
								<router-link to="/admin/users" class="dropdown-item" active-class="active">
									<i class="fa fa-users fa-fw"></i> Users
								</router-link>
							</li>
						</ul>
					</li>
				</ul>
				<div class="d-flex gap-2 py-2 py-md-0" v-if="!logged_in">
					<router-link to="/register" class="btn btn-sm btn-outline-secondary">
						<i class="fa fa-user-plus"></i> Register
					</router-link>
					<router-link to="/login" class="btn btn-sm btn-primary">
						<i class="fa fa-right-to-bracket"></i> Login
					</router-link>
				</div>
				<ul class="navbar-nav" v-if="claims">
					<li class="nav-item dropdown">
						<button class="nav-link lh-user-toggle dropdown-toggle" type="button"
							:aria-expanded="menu == 'user'" @click="toggle_menu('user')">
							<span class="lh-avatar">{{initial}}</span>
							<span>{{claims.name}}</span>
						</button>
						<ul class="dropdown-menu dropdown-menu-end" :class="{show: menu == 'user'}">
							<li class="dropdown-header">
								Signed in as <strong class="text-body">{{claims.name}}</strong>
								<span class="badge text-bg-warning ms-1" v-if="claims.role == 'ADMIN'">admin</span>
							</li>
							<li><hr class="dropdown-divider"></li>
							<li>
								<router-link to="/profile" class="dropdown-item" active-class="active">
									<i class="fa fa-user fa-fw"></i> Profile
								</router-link>
							</li>
							<li>
								<button class="dropdown-item" type="button" @click="logout">
									<i class="fa fa-right-from-bracket fa-fw"></i> Logout
								</button>
							</li>
						</ul>
					</li>
				</ul>
			</div>
		</div>
	</nav>
</template>
