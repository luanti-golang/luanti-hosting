// copies the vendored browser libraries from node_modules into lib/
const fs = require("fs");
const path = require("path");

const root = path.join(__dirname, "..");
const files = {
	"vue/dist/vue.global.js": "vue.global.js",
	"vue/dist/vue.global.prod.js": "vue.global.prod.js",
	"vue-router/dist/vue-router.global.js": "vue-router.global.js",
	"vue-router/dist/vue-router.global.prod.js": "vue-router.global.prod.js",
	"bootstrap/dist/css/bootstrap.min.css": "bootstrap.min.css",
	"@fortawesome/fontawesome-free/css/all.min.css": "fontawesome/css/all.min.css",
	"@fortawesome/fontawesome-free/webfonts": "fontawesome/webfonts"
};

for (const [src, dst] of Object.entries(files)) {
	const from = path.join(root, "node_modules", src);
	const to = path.join(root, "lib", dst);
	fs.mkdirSync(path.dirname(to), { recursive: true });
	fs.cpSync(from, to, { recursive: true });
}
console.log("copied vendored libraries to lib/");
