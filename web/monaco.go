//go:build !slim

package web

import _ "embed"

// The editor Sprintless Coder is built on: Monaco, the editor of VS Code,
// packed by dev/monaco.sh. It is kept packed, which is a quarter of its size.
//
//go:embed monaco.zip
var monaco []byte
