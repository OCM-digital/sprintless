//go:build tools

package tools

import "embed"

//go:embed builds/*.gz
var embedded embed.FS

func init() { builds = embedded }
