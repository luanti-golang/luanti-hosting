import type { ComposeOptions } from "../types";

// the compose options a form starts with: the bundled Traefik
export function new_compose_options(): ComposeOptions {
	return {
		acme_email: "",
		external_traefik: false,
		traefik_dynamic_dir: "/etc/traefik/dynamic",
		traefik_entrypoint: "websecure",
		traefik_certresolver: "",
		traefik_network: "host",
		traefik_docker_network: "",
		published_udp_ports: "",
	};
}
