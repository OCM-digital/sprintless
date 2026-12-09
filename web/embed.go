// Package web holds the website, built into the binary.
package web

import "embed"

// Files is the website: plain HTML, CSS and JavaScript with no build step, and the logo.
//
//go:embed index.html style.css app.js mark.png wordmark.png favicon.png intro.jpg track.webp
var Files embed.FS
