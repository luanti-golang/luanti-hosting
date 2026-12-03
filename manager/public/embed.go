// Package public holds the manager's web frontend.
package public

import "embed"

// Webapp is the built frontend. lib/ is filled by `npm ci` (postinstall copies
// the vendored libraries there) and js/bundle.js by `npm run bundle`; without
// them the app falls back to loading js/main.js as an ES module.
//
//go:embed index.html js assets lib
var Webapp embed.FS
