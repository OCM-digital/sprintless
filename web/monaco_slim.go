//go:build slim

package web

// The sprintless tool on a developer's machine serves no website, so the
// builds of it that the server hands out leave the editor out.
var monaco []byte
