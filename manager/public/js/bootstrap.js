// loads vue (debug builds on localhost), then the app bundle,
// falling back to the unbundled ES modules when no bundle was built
(function() {
	const dev = location.hostname == "localhost";
	const scripts = [
		dev ? "lib/vue.global.js" : "lib/vue.global.prod.js",
		dev ? "lib/vue-router.global.js" : "lib/vue-router.global.prod.js"
	];

	function load(i) {
		if (i < scripts.length) {
			const s = document.createElement("script");
			s.src = scripts[i];
			s.onload = () => load(i + 1);
			document.body.appendChild(s);
			return;
		}
		const bundle = document.createElement("script");
		bundle.src = "js/bundle.js";
		bundle.onerror = () => {
			const m = document.createElement("script");
			m.src = "js/main.js";
			m.type = "module";
			document.body.appendChild(m);
		};
		document.body.appendChild(bundle);
	}
	load(0);
})();
