// Package web holds the website, built into the binary.
package web

import (
	"archive/zip"
	"bytes"
	"embed"
	"io/fs"
	"strings"
	"sync"
)

// Files is the website: plain HTML, CSS and JavaScript with no build step, and the logo.
//
//go:embed index.html style.css app.js coder.js intake.js intake.css widget.html widget.js mark.png wordmark.png favicon.png intro.jpg track.webp slogan.webp
var Files embed.FS

var unpack = sync.OnceValues(func() (fs.FS, string) {
	if len(monaco) == 0 {
		return nil, ""
	}
	files, err := zip.NewReader(bytes.NewReader(monaco), int64(len(monaco)))
	if err != nil {
		return nil, ""
	}
	version, _ := fs.ReadFile(files, "VERSION")
	return files, strings.TrimSpace(string(version))
})

// Monaco returns the files of the editor, or nil when they cannot be read.
func Monaco() fs.FS {
	files, _ := unpack()
	return files
}

// MonacoVersion is the version of the editor that is packed, which its
// address carries.
func MonacoVersion() string {
	_, version := unpack()
	return version
}
