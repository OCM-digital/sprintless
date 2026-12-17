package model

import (
	"fmt"
	"slices"
	"strings"
)

// Tech is a technology a project can be made of.
type Tech struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	About string `json:"about"`
}

// CatalogTest is a test Sprintless comes with. A project that adds one has
// it without writing anything in its Makefile.
type CatalogTest struct {
	ID    string `json:"id"`             // the technology and the name, as in nextjs/types
	Tech  string `json:"tech,omitempty"` // empty for a test that fits any project
	Kind  string `json:"kind"`           // a suite or a review
	Name  string `json:"name"`
	About string `json:"about"`
	// Suites: what is run in the project's folder. A test-<name> target in
	// the project's own Makefile takes its place when there is one.
	Command  string `json:"command,omitempty"`
	Duration string `json:"duration,omitempty"`
	// The only runner it can be on, when it cannot be on any.
	RunsOn string `json:"runsOn,omitempty"`
	// What has to be in place for it to pass, beyond what every project
	// has. Whoever adds it is told before it is added.
	Setup []string `json:"setup,omitempty"`
}

// Techs is what Sprintless knows how to test.
var Techs = []Tech{
	{ID: "nextjs", Name: "Next.js", About: "A website or web app on Next.js and TypeScript"},
	{ID: "node", Name: "Node.js", About: "Anything with a package.json and npm"},
	{ID: "go", Name: "Go", About: "A Go module"},
	{ID: "python", Name: "Python", About: "A Python project"},
}

// CatalogRequirements is the AI review that holds a change up against the
// requirements it covers. The Sprintless server carries it out.
const CatalogRequirements = "any/requirements"

// CatalogFromZero is the test that a project works from a fresh copy. Every
// project has it while developing, so nothing leaves a developer's machine
// that only works there.
const CatalogFromZero = "any/from-zero"

// Catalog is the tests Sprintless comes with: some for a technology, some
// for any project.
var Catalog = []CatalogTest{
	{ID: "nextjs/types", Tech: "nextjs", Kind: KindSuite, Name: "types", Command: "npx tsc --noEmit", Duration: "20 s",
		Setup: []string{"A tsconfig.json at the top of the repository.", "TypeScript among the dependencies that make setup installs."},
		About: "The TypeScript compiler finds no type errors."},
	{ID: "nextjs/lint", Tech: "nextjs", Kind: KindSuite, Name: "lint", Command: "npx eslint .", Duration: "20 s",
		Setup: []string{"ESLint among the dependencies that make setup installs.", "An eslint.config file with the rules the project keeps."},
		About: "ESLint finds nothing, with the rules the project has set."},
	{ID: "nextjs/build", Tech: "nextjs", Kind: KindSuite, Name: "build", Command: "npx next build", Duration: "1 min",
		Setup: []string{"Whatever the build reads from the environment is there where the test runs."},
		About: "The site builds for production, every page of it."},

	{ID: "node/audit", Tech: "node", Kind: KindSuite, Name: "audit", Command: "npm audit --audit-level=high", Duration: "5 s",
		Setup: []string{"The npm registry can be reached from where the test runs."},
		About: "No dependency has a known vulnerability rated high or critical."},
	{ID: "node/lockfile", Tech: "node", Kind: KindSuite, Name: "lockfile", Command: "npm ci --dry-run --ignore-scripts", Duration: "5 s",
		Setup: []string{"A package-lock.json that is committed."},
		About: "package-lock.json matches package.json, so everyone installs the same."},

	{ID: "go/vet", Tech: "go", Kind: KindSuite, Name: "vet", Command: "go vet ./...", Duration: "10 s",
		About: "go vet finds no suspicious constructs."},
	{ID: "go/format", Tech: "go", Kind: KindSuite, Name: "format", Command: `test -z "$(gofmt -l .)"`, Duration: "2 s",
		About: "Every file is formatted the way gofmt leaves it."},
	{ID: "go/unit", Tech: "go", Kind: KindSuite, Name: "unit", Command: "go test ./...", Duration: "30 s",
		About: "The tests of every package pass."},
	{ID: "go/vulnerabilities", Tech: "go", Kind: KindSuite, Name: "vulnerabilities", Command: "go run golang.org/x/vuln/cmd/govulncheck@latest ./...", Duration: "30 s",
		Setup: []string{"The internet can be reached from where the test runs: govulncheck is fetched each time."},
		About: "No known vulnerability is reachable from the code."},

	{ID: "python/compile", Tech: "python", Kind: KindSuite, Name: "compile", Command: "python3 -m compileall -q .", Duration: "5 s",
		About: "Every Python file compiles."},
	{ID: "python/unit", Tech: "python", Kind: KindSuite, Name: "unit", Command: "python3 -m pytest", Duration: "30 s",
		Setup: []string{"pytest among what make setup installs."},
		About: "The tests pytest finds pass."},

	{ID: CatalogRequirements, Kind: KindReview, Name: "Check changes against requirements", RunsOn: RunnerSprintless,
		Setup: []string{"An Anthropic key, which an administrator sets on the administration page.", "Changes that are started from requirements: those are what it holds a change up against."},
		About: "Claude reads what the change does and holds it up against the requirements it covers. It fails when something asked for is missing."},
	{ID: CatalogFromZero, Kind: KindSuite, Name: "from-zero", Command: "sprintless from-zero", Duration: "3 min",
		About: "What is committed is put in an empty folder, set up with make setup, packaged and started, and has to answer: the project works on a machine that has never seen it."},
	{ID: "any/conflict-markers", Kind: KindSuite, Name: "conflict-markers", Command: `! git grep -nE '^(<<<<<<<|>>>>>>>)( |$)'`, Duration: "1 s",
		About: "No file still carries the markers of a merge that was not finished."},
}

// CatalogEntry returns the test Sprintless comes with under an ID.
func CatalogEntry(id string) (CatalogTest, bool) {
	i := slices.IndexFunc(Catalog, func(c CatalogTest) bool { return c.ID == id })
	if i < 0 {
		return CatalogTest{}, false
	}
	return Catalog[i], true
}

// requirement is the test as a project has it.
func (c CatalogTest) requirement() Requirement {
	r := Requirement{Kind: c.Kind, Name: c.Name, Catalog: c.ID, Duration: c.Duration}
	if c.Kind == KindSuite {
		r.ID, r.Detail = c.Name, c.Command
	} else {
		_, name, _ := strings.Cut(c.ID, "/")
		r.ID, r.Detail = "ai-"+name, "Claude, on the Sprintless server"
	}
	return r
}

// TechOf returns what a project is made of, going by the names of the files
// at the top of its repository.
func TechOf(files []string) []string {
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return slices.Contains(files, n) })
	}
	found := map[string]bool{
		"nextjs": has("next.config.js", "next.config.mjs", "next.config.ts", "next.config.cjs"),
		"node":   has("package.json"),
		"go":     has("go.mod"),
		"python": has("pyproject.toml", "requirements.txt", "setup.py", "Pipfile"),
	}
	out := []string{}
	for _, t := range Techs {
		if found[t.ID] {
			out = append(out, t.ID)
		}
	}
	return out
}

// SetTech says what a project is made of, beside what its repository shows.
func (s *Store) SetTech(projectID string, tech []string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	// Kept in the order Sprintless lists them, each once.
	kept := []string{}
	for _, t := range Techs {
		// What the repository shows is not kept as something said by hand.
		if slices.Contains(tech, t.ID) && !slices.Contains(p.TechFound, t.ID) {
			kept = append(kept, t.ID)
		}
	}
	for _, id := range tech {
		if !slices.ContainsFunc(Techs, func(t Tech) bool { return t.ID == id }) {
			return ProjectView{}, fmt.Errorf("Sprintless does not know the technology %q: %w", id, ErrInvalid)
		}
	}
	p.Tech = kept
	return p.view(), nil
}

// AddFromCatalog gives a project one of the tests Sprintless comes with. It
// lands outside the pipeline, ready to be put in a gate.
func (s *Store) AddFromCatalog(projectID, id string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	c, ok := CatalogEntry(id)
	if !ok {
		return ProjectView{}, fmt.Errorf("Sprintless comes with no test %q: %w", id, ErrNotFound)
	}
	r := c.requirement()
	if _, exists := p.kind(r.ID); exists {
		if c.Kind == KindSuite {
			return ProjectView{}, fmt.Errorf("The project already has a test called %q: %w", r.Name, ErrInvalid)
		}
		return ProjectView{}, fmt.Errorf("The project already has %q: %w", r.Name, ErrInvalid)
	}
	p.Unassigned = append(p.Unassigned, r)
	return p.view(), nil
}

// A Review is an AI review a change is waiting for on the Sprintless server.
type Review struct {
	Project     string // the repository's name
	Item        string
	Requirement string
	Catalog     string
	Title       string
	About       string
	Branch      string
	Commit      string    // the commit the change was merged as, once it is
	Features    []Feature // the requirements the change covers
	Result      Result    // how it went the last time, if it has run
}

// Reviews returns the AI reviews that changes are waiting for on the
// Sprintless server, whether they have run or not: a change that has got new
// commits since is reviewed again.
func (s *Store) Reviews() []Review {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Review
	for _, p := range s.projects {
		for _, it := range p.Items {
			g := p.gate(it.Gate)
			if g == nil {
				continue
			}
			for _, r := range g.Requirements {
				if r.Kind != KindReview || r.Catalog == "" || r.RunsOn != RunnerSprintless {
					continue
				}
				v := Review{
					Project: p.ID, Item: it.ID, Requirement: r.ID, Catalog: r.Catalog,
					Title: it.Title, About: it.About, Branch: it.Branch, Commit: it.Commit, Result: it.Results[r.ID],
				}
				for _, e := range p.Epics {
					for _, f := range e.Features {
						if f.ItemID == it.ID {
							v.Features = append(v.Features, f)
						}
					}
				}
				out = append(out, v)
			}
		}
	}
	return out
}
