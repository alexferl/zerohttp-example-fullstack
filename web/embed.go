// Package web embeds the built SPA.
//
// The embedded directory is web/dist, produced by `npm run build`. A committed
// .gitignore inside it lets the package compile before the first frontend
// build: the embed sees one dotfile and Go is satisfied.
package web

import "embed"

// Dist holds the production build of the SPA. Run `make build-web` (or
// `npm run build`) in web/ to populate it.
//
//go:embed all:dist
var Dist embed.FS
