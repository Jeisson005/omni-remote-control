// Package web embeds the omni panel: an Angular + PrimeNG app in this folder,
// built into dist/browser (npm ci && npx ng build; the Dockerfile does it).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist/browser
var dist embed.FS

// FS is the built panel, rooted at its index.html.
var FS, _ = fs.Sub(dist, "dist/browser")
