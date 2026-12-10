// Package templates holds the project template that comes with Sprintless,
// built into the binary. The server puts it in an organization that has no
// template of its own to start projects from.
package templates

import (
	"embed"
	"io/fs"
)

// Only what belongs in a new project is named: the folder also holds what
// running the template leaves behind, such as node_modules. A file added to
// the template is added here too; the test says when one is forgotten.
//
//go:embed nextjs/.github nextjs/.gitignore nextjs/AGENTS.md nextjs/CLAUDE.md nextjs/Makefile nextjs/README.md
//go:embed nextjs/app nextjs/crawl nextjs/e2e nextjs/lib nextjs/netlify nextjs/public
//go:embed nextjs/mise.toml nextjs/next.config.ts nextjs/package-lock.json nextjs/package.json
//go:embed nextjs/playwright.config.ts nextjs/tsconfig.json
var files embed.FS

// Name is what the repository the template is put in is called.
const Name = "sprintless-nextjs-template"

// About is what the repository says about itself.
const About = "Start a Sprintless project from this: a Next.js website with a backend"

// Files returns the template as a new project's files.
func Files() fs.FS {
	sub, err := fs.Sub(files, "nextjs")
	if err != nil {
		panic(err)
	}
	return sub
}
