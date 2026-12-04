package github

import (
	"encoding/base64"
	"strings"
)

// decode reads a file's content as GitHub sends it: base64, broken into lines.
func decode(content string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(content, "\n", ""))
	return string(data), err
}
