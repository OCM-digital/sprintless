// Package tools holds the sprintless tool built for each kind of machine
// developers use, for the server to hand out. `make package` builds them and
// puts them in the server's binary with the build tag tools; without it, as
// when Sprintless itself is developed, there are none, and the server hands
// out the program it runs as.
package tools

import (
	"compress/gzip"
	"io"
	"io/fs"
)

// Platforms are the kinds of machine the tool is built for, as Go names
// them: the system and the chip.
var Platforms = []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"}

// builds is set by embed.go when the server is built with the tag tools.
var builds fs.FS

// Bundled reports whether the server carries builds of the tool.
func Bundled() bool { return builds != nil }

// Open returns the tool built for a platform, such as darwin-arm64.
func Open(platform string) (io.ReadCloser, bool) {
	if builds == nil {
		return nil, false
	}
	f, err := builds.Open("builds/sprintless-" + platform + ".gz")
	if err != nil {
		return nil, false
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, false
	}
	return struct {
		io.Reader
		io.Closer
	}{z, f}, true
}
