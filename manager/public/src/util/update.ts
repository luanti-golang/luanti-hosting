// the tag or digest of an image reference, like agentapi.ImageVersion
export function image_version(ref: string): string {
	const at = ref.indexOf("@");
	if (at >= 0) {
		return ref.substring(at + 1);
	}
	const colon = ref.lastIndexOf(":");
	return colon > ref.lastIndexOf("/") ? ref.substring(colon + 1) : "";
}

// the version an agent or relay should run: its override, else the global one
export function update_target(override: string, global: string): string {
	return override || global;
}
