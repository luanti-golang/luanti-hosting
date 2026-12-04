<script setup lang="ts">
// edits relay settings; the name is only editable on create
import type { RelaySettings } from "../types";

defineProps<{ create: boolean }>();
const r = defineModel<RelaySettings>({ required: true });
</script>

<template>
	<div class="row g-2">
		<div class="col-md-6">
			<label class="form-label">Name (DNS label)</label>
			<input class="form-control" v-model="r.name" :disabled="!create" placeholder="relay-1"
				pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" maxlength="63" required>
		</div>
		<div class="col-md-6">
			<label class="form-label">Alias</label>
			<input class="form-control" v-model="r.alias" placeholder="Display name">
		</div>
		<div class="col-md-4">
			<label class="form-label">Public port range start</label>
			<input class="form-control" type="number" min="1024" max="65535" v-model.number="r.port_range_start">
			<div class="form-text">One UDP port per server.</div>
		</div>
		<div class="col-md-4">
			<label class="form-label">Public port range end</label>
			<input class="form-control" type="number" min="1024" max="65535" v-model.number="r.port_range_end">
		</div>
		<div class="col-md-4">
			<label class="form-label">Tunnel port</label>
			<input class="form-control" type="number" min="1024" max="65535" v-model.number="r.tunnel_port">
			<div class="form-text">TCP and UDP, where agents connect. Outside the range.</div>
		</div>
		<div class="col-md-6" v-if="!create">
			<label class="form-label">Relay version override</label>
			<input class="form-control" v-model.trim="r.relay_version_override" placeholder="follow the global version">
			<div class="form-text">
				An image tag or digest this relay runs instead of the <router-link to="/admin/updates">global version</router-link>.
			</div>
		</div>
		<div class="col-md-6" v-if="create">
			<label class="form-label">ACME email</label>
			<input class="form-control" type="email" v-model="r.acme_email" placeholder="ops@example.org">
			<div class="form-text">
				Traefik next to the relay serves mtui over HTTPS with Let's Encrypt certificates. Only goes into the
				compose file. Leave empty for the manager's default.
			</div>
		</div>
	</div>
</template>
