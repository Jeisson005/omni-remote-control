// Package web embeds the omni panel (plain HTML/CSS/JS, no build step).
package web

import "embed"

//go:embed index.html app.js style.css favicon.svg
var FS embed.FS
