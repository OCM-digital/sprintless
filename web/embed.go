// Package web holds the website, built into the binary.
package web

import "embed"

// Files is the website: plain HTML, CSS and JavaScript with no build step.
//
//go:embed index.html style.css app.js
var Files embed.FS
