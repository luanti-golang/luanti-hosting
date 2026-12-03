import fs from "node:fs";
import { defineConfig, type Plugin } from "vite";
import vue from "@vitejs/plugin-vue";

// dist/README.md is tracked so that the go:embed compiles before the first
// build; vite empties dist on every build, so this puts it back
function keepReadme(): Plugin {
	const file = "dist/README.md";
	let text = "";
	return {
		name: "keep-readme",
		apply: "build",
		buildStart() {
			if (fs.existsSync(file)) {
				text = fs.readFileSync(file, "utf8");
			}
		},
		writeBundle() {
			if (text) {
				fs.writeFileSync(file, text);
			}
		}
	};
}

// the dev server proxies the API to a running manager
const manager = process.env.MANAGER_URL || "http://localhost:8080";

export default defineConfig({
	plugins: [vue(), keepReadme()],
	// relative asset urls: the app works under any path prefix
	base: "./",
	build: {
		outDir: "dist",
		emptyOutDir: true,
		sourcemap: true
	},
	server: {
		proxy: {
			"/api": manager,
			"/oauth_callback": manager
		}
	}
});
