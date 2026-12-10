// Package templates holds the project templates that come with Sprintless,
// built into the binary. The server puts each of them in an organization
// that has no repository of its name, so there is always something to start
// a project from.
package templates

import (
	"embed"
	"io/fs"
)

// Only what belongs in a new project is named: the folders also hold what
// running a template leaves behind, such as node_modules. A file added to a
// template is added here too; the test says when one is forgotten.
//
//go:embed nextjs/.github nextjs/.gitignore nextjs/AGENTS.md nextjs/CLAUDE.md nextjs/Makefile nextjs/README.md
//go:embed nextjs/app nextjs/crawl nextjs/e2e nextjs/lib nextjs/netlify nextjs/public
//go:embed nextjs/mise.toml nextjs/netlify.toml nextjs/next.config.ts nextjs/package-lock.json nextjs/package.json
//go:embed nextjs/playwright.config.ts nextjs/tsconfig.json
//go:embed static/.github static/.gitignore static/AGENTS.md static/CLAUDE.md static/Makefile static/README.md
//go:embed static/checks static/crawl static/e2e static/netlify static/site
//go:embed static/build.js static/serve.js static/mise.toml static/netlify.toml
//go:embed static/package-lock.json static/package.json static/playwright.config.ts
var files embed.FS

// Template is one of the templates that come with Sprintless.
type Template struct {
	// Name is what the repository the template is put in is called.
	Name string
	// About is what the repository says about itself.
	About string
	// Dir is the folder here that holds it.
	Dir string
}

// All is every template that comes with Sprintless.
var All = []Template{
	{Name: "sprintless-nextjs-template", About: "Start a Sprintless project from this: a Next.js website with a backend", Dir: "nextjs"},
	{Name: "sprintless-static-template", About: "Start a Sprintless project from this: a static website with no backend", Dir: "static"},
}

// Files returns the template as a new project's files.
func (t Template) Files() fs.FS {
	sub, err := fs.Sub(files, t.Dir)
	if err != nil {
		panic(err)
	}
	return sub
}
