// Package web embeds the built panel. main passes Dist rooted at dist.
package web

import "embed"

// Dist is the Vite build. A checkout with only dist/.gitkeep has no index.html,
// and the server then reports that the panel is not built into the binary.
//
//go:embed all:dist
var Dist embed.FS
