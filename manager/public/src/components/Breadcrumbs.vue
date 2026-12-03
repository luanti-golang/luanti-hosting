<script setup lang="ts">
// the trail from home to the current page, built from the routes' meta.parent
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { get_crumb_label } from "../service/breadcrumb";

interface Crumb {
	label: string;
	icon?: string;
	// unset for the current page and for groups without a page
	to?: string;
}

const route = useRoute();
const router = useRouter();

const crumbs = computed(() => {
	const list: Crumb[] = [{
		label: get_crumb_label() || route.meta.title || "",
		icon: route.meta.icon
	}];
	let parent = route.meta.parent;
	// the limit guards against a cycle in the routes
	for (let i = 0; parent && i < 10; i++) {
		const record = router.getRoutes().find(r => r.name == parent);
		if (!record) {
			break;
		}
		list.unshift({
			label: record.meta.title || String(record.name),
			icon: record.meta.icon,
			to: record.redirect ? undefined : record.path
		});
		parent = record.meta.parent;
	}
	return list;
});
</script>

<template>
	<nav aria-label="breadcrumb" class="lh-breadcrumbs" v-if="route.meta.parent">
		<ol class="breadcrumb mb-0">
			<li v-for="(c, i) in crumbs" :key="i" class="breadcrumb-item"
				:class="{active: i == crumbs.length - 1}" :aria-current="i == crumbs.length - 1 ? 'page' : undefined">
				<router-link v-if="c.to" :to="c.to">
					<i class="fa fa-fw me-1" :class="c.icon" v-if="c.icon"></i>
					<span :class="{'visually-hidden': i == 0}">{{c.label}}</span>
				</router-link>
				<template v-else>
					<i class="fa fa-fw me-1" :class="c.icon" v-if="c.icon && i < crumbs.length - 1"></i>
					{{c.label}}
				</template>
			</li>
		</ol>
	</nav>
</template>
