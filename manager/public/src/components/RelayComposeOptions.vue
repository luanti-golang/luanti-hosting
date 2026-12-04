<script setup lang="ts">
// options for a generated relay compose file: the bundled Traefik with its ACME
// email, or a Traefik already running on the relay host
import type { ComposeOptions } from "../types";

// range: the relay's public port range, the default published UDP ports
const props = defineProps<{ range?: [number, number] }>();
const o = defineModel<ComposeOptions>({ required: true });
</script>

<template>
	<div class="row g-2">
		<div class="col-12">
			<div class="form-check">
				<input class="form-check-input" type="checkbox" id="external-traefik" v-model="o.external_traefik">
				<label class="form-check-label" for="external-traefik">Use a Traefik already running on the relay host</label>
			</div>
			<div class="form-text">
				Leaves the bundled Traefik out. The relay writes its routers into a directory that Traefik's file
				provider watches (<code>--providers.file.directory</code> with <code>--providers.file.watch=true</code>).
			</div>
		</div>
		<div class="col-md-6" v-if="!o.external_traefik">
			<label class="form-label">ACME email</label>
			<input class="form-control" type="email" v-model="o.acme_email" placeholder="ops@example.org">
			<div class="form-text">
				Traefik next to the relay serves mtui over HTTPS with Let's Encrypt certificates.
				Leave empty for the manager's default.
			</div>
		</div>
		<template v-else>
			<div class="col-md-6">
				<label class="form-label">Dynamic config directory</label>
				<input class="form-control" v-model.trim="o.traefik_dynamic_dir" placeholder="/etc/traefik/dynamic"
					pattern="/[A-Za-z0-9._/\-]*" required>
				<div class="form-text">The directory on the relay host that the file provider watches.</div>
			</div>
			<div class="col-md-6">
				<label class="form-label">Traefik network</label>
				<select class="form-select" v-model="o.traefik_network">
					<option value="host">host network</option>
					<option value="bridge">docker bridge network</option>
					<option value="docker">docker network, shared with the relay</option>
				</select>
				<div class="form-text" v-if="o.traefik_network == 'bridge'">
					On a bridge network Traefik reaches the relay at <code>host.docker.internal:7480</code> and needs
					<code>extra_hosts: ["host.docker.internal:host-gateway"]</code>.
				</div>
				<div class="form-text" v-else-if="o.traefik_network == 'docker'">
					The relay joins Traefik's network instead of the host network and publishes the tunnel port and
					the UDP ports below.
				</div>
			</div>
			<template v-if="o.traefik_network == 'docker'">
				<div class="col-md-6">
					<label class="form-label">Traefik's docker network</label>
					<input class="form-control" v-model.trim="o.traefik_docker_network" placeholder="proxy"
						pattern="[A-Za-z0-9][A-Za-z0-9_.\-]*" required>
					<div class="form-text">An existing network, not <code>internal</code>: the relay needs to reach the manager.</div>
				</div>
				<div class="col-md-6">
					<label class="form-label">Published UDP ports</label>
					<input class="form-control" v-model.trim="o.published_udp_ports"
						:placeholder="props.range ? `${props.range[0]}-${props.range[1]}` : '30000-30019'"
						pattern="\s*[0-9]+(\s*-\s*[0-9]+)?(\s*,\s*[0-9]+(\s*-\s*[0-9]+)?)*\s*">
					<div class="form-text">
						Ports and ranges within the port range; empty publishes all of it. A server on a port
						that is not published shows an error.
					</div>
				</div>
			</template>
			<div class="col-md-6">
				<label class="form-label">TLS entrypoint</label>
				<input class="form-control" v-model.trim="o.traefik_entrypoint" placeholder="websecure">
			</div>
			<div class="col-md-6">
				<label class="form-label">Certificate resolver</label>
				<input class="form-control" v-model.trim="o.traefik_certresolver" placeholder="none">
				<div class="form-text">Its ACME resolver. Empty: a certificate Traefik already has, e.g. a wildcard.</div>
			</div>
		</template>
	</div>
</template>
