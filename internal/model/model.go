// Package model holds the pipeline and the rule that decides whether
// something may pass a gate.
//
// A pipeline is a row of steps of three kinds:
//
//   - an environment is a place the software lives (local, test, production)
//   - an action is something that happens (open pull request, merge, deploy)
//   - a gate stands in front of an action and lists what must be true first
//
// Environments do no work. The work is done by runners: every requirement in a
// gate and every action is carried out on one of them. The checks done while
// developing only run on the developer's machine, and nothing after them does,
// because no developer is there. AI reviews only run where an agent can, and
// nobody approves their own work from their own machine.
//
// What moves through the pipeline is a change: a named piece of work that
// covers some features. It starts as a branch on a developer's machine,
// becomes a pull request and then a version, and keeps its name all the way.
// It waits at a gate until everything the gate asks for is met; then the
// actions behind the gate happen and it stops at the next gate.
package model

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Step kinds.
const (
	StepEnvironment = "environment"
	StepAction      = "action"
	StepGate        = "gate"
)

// Requirement kinds.
const (
	KindSuite    = "suite"    // a `make test-<name>` target
	KindApproval = "approval" // a person must approve
	KindReview   = "review"   // an AI agent must review
)

// Check statuses and item states.
const (
	StatusPassed  = "passed"
	StatusFailed  = "failed"
	StatusRunning = "running"
	StatusWaiting = "waiting"

	StateBlocked = "blocked"
	StateRunning = "running"
	StateWaiting = "waiting"
	StateReady   = "ready"
	StateDone    = "done"
)

// Requirement is one thing a gate demands.
//
// A suite is a `make test-<name>` target. Nobody types suites into
// Sprintless: the Makefile is where they are defined, and they are found
// there. A developer adds one on a change; when the change is merged it is
// there for everyone, in no gate until someone puts it in one.
type Requirement struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	RunsOn   string `json:"runsOn,omitempty"`   // runner ID, in a gate only
	Detail   string `json:"detail,omitempty"`   // approver, or agent and model
	Duration string `json:"duration,omitempty"` // typical run time, suites only
	// The change that added this suite to the Makefile. Until that change is
	// merged the suite only exists on its branch, so it cannot be put in a
	// gate. Once it is in a gate it is no longer new, and this is cleared.
	AddedBy string `json:"addedBy,omitempty"`
}

// Step is an environment, an action or a gate.
type Step struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	Name         string        `json:"name"`
	Version      string        `json:"version,omitempty"`      // environments
	URL          string        `json:"url,omitempty"`          // environments
	Developer    bool          `json:"developer,omitempty"`    // actions: the developer is present
	Local        bool          `json:"local,omitempty"`        // gates: part of local development, so only on the developer's machine
	Requirements []Requirement `json:"requirements,omitempty"` // gates
	RunsOn       string        `json:"runsOn,omitempty"`       // actions: the runner that carries it out
	Fixed        bool          `json:"fixed,omitempty"`        // actions: can only happen where it is
	From         string        `json:"from,omitempty"`         // actions: the environment the code comes from
	To           string        `json:"to,omitempty"`           // actions: the environment it delivers to
	Detail       string        `json:"detail,omitempty"`       // actions: how it is done; environments: a note
	Builds       bool          `json:"builds,omitempty"`       // actions: makes a build and gives it the next version
	Merges       bool          `json:"merges,omitempty"`       // actions: merges the pull request on GitHub
}

// Runner is a place that does work: it runs tests and carries out actions.
type Runner struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	Developer bool   `json:"developer,omitempty"` // only usable while the developer is present
	Reviews   bool   `json:"reviews,omitempty"`   // AI agents can run here
}

// Result is the outcome of one requirement for one item.
type Result struct {
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
	Log     string `json:"log,omitempty"`
}

// Item is a change on its way through the pipeline.
type Item struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`  // the shape it has now: branch, pr or release
	Title string `json:"title"` // the name the developer gave the change
	Ref   string `json:"ref"`   // branch name, pull request number or version
	// The branch the change is developed on. It keeps it when Ref moves on.
	Branch string `json:"branch,omitempty"`
	Owner  string `json:"owner,omitempty"`
	About  string `json:"about,omitempty"` // the developer's description of the change
	// What the developer's machine has that the branch on GitHub does not,
	// as the sprintless tool on the machine reports it. Empty means clean.
	Unsynced string `json:"unsynced,omitempty"`
	// A draft is there to be looked at, not merged: it gets its preview and
	// its checks, but no gate lets it through until it is marked ready. A draft
	// is a Sprintless thing. GitHub only gets a pull request when it is ready.
	Draft bool `json:"draft,omitempty"`
	// Why GitHub would not do what the pipeline asked, when it would not.
	Problem string            `json:"problem,omitempty"`
	Gate    string            `json:"gateId"`
	Results map[string]Result `json:"results,omitempty"` // keyed by requirement ID
}

// Check is a requirement together with its result for one item.
type Check struct {
	RequirementID string `json:"requirementId"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	RunsOn        string `json:"runsOn,omitempty"`
	Status        string `json:"status"`
	Summary       string `json:"summary,omitempty"`
	Log           string `json:"log,omitempty"`
}

// ItemView is an item evaluated against the gate it is waiting at.
type ItemView struct {
	Item
	State    string    `json:"state"`
	Checks   []Check   `json:"checks"`
	Features []Feature `json:"features"` // what the change covers
}

// Epic is a large piece of work, split into features. Both live in the task
// system (GitHub issues and sub-issues); Sprintless only shows them.
type Epic struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Ref      string    `json:"ref"`
	Features []Feature `json:"features"`
}

// Feature is one deliverable part of an epic.
type Feature struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Ref      string `json:"ref"`
	Status   string `json:"status"` // todo, doing or done
	Assignee string `json:"assignee,omitempty"`
	ItemID   string `json:"itemId,omitempty"` // the branch, pull request or release carrying it
}

// Project is one repository and its pipeline.
type Project struct {
	ID         string
	Name       string
	Repo       string
	Members    []string // people with access to the repository; only they see the project
	Runners    []Runner // drawn as layers, top to bottom
	Steps      []Step
	Unassigned []Requirement // requirements that exist but are in no gate
	Items      []Item
	Epics      []Epic
	Checkouts  map[string]string // which change is checked out on which developer machine

	forge Forge // GitHub, when the project is a real repository
}

// Forge is what the pipeline asks of GitHub.
type Forge interface {
	// OpenPullRequest opens a pull request for a pushed branch and returns its number.
	OpenPullRequest(repo, branch, title, body string) (int, error)
	// Merge merges a pull request.
	Merge(repo string, number int) error
}

// ProjectView is what the website receives.
type ProjectView struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Repo       string            `json:"repo"`
	Members    []string          `json:"members"`
	Runners    []Runner          `json:"runners"`
	Steps      []Step            `json:"steps"`
	Unassigned []Requirement     `json:"unassigned"`
	Items      []ItemView        `json:"items"`
	Epics      []Epic            `json:"epics"`
	Checkouts  map[string]string `json:"checkouts"`
}

// Evaluate decides whether the gate an item is waiting at lets it through.
func Evaluate(p *Project, it Item) ItemView {
	v := ItemView{Item: it, State: StateDone, Checks: []Check{}}
	g := p.gate(it.Gate)
	if g == nil {
		return v
	}
	failed, running, waiting := false, false, false
	for _, r := range g.Requirements {
		res, ok := it.Results[r.ID]
		if !ok {
			res = Result{Status: StatusWaiting}
		}
		switch res.Status {
		case StatusFailed:
			failed = true
		case StatusRunning:
			running = true
		case StatusPassed:
		default:
			waiting = true
		}
		v.Checks = append(v.Checks, Check{
			RequirementID: r.ID, Kind: r.Kind, Name: r.Name, RunsOn: r.RunsOn,
			Status: res.Status, Summary: res.Summary, Log: res.Log,
		})
	}
	switch {
	case failed:
		v.State = StateBlocked
	case running:
		v.State = StateRunning
	case waiting:
		v.State = StateWaiting
	case it.Draft:
		v.State = StateWaiting // everything is met, but it is not meant to be merged yet
	default:
		v.State = StateReady
	}
	return v
}

func (p *Project) view() ProjectView {
	v := ProjectView{
		ID: p.ID, Name: p.Name, Repo: p.Repo,
		Members: p.Members, Runners: p.Runners, Steps: p.Steps, Unassigned: p.Unassigned,
		Items: make([]ItemView, 0, len(p.Items)),
		Epics: p.Epics, Checkouts: p.Checkouts,
	}
	if v.Checkouts == nil {
		v.Checkouts = map[string]string{}
	}
	if v.Epics == nil {
		v.Epics = []Epic{}
	}
	if v.Unassigned == nil {
		v.Unassigned = []Requirement{}
	}
	for _, it := range p.Items {
		iv := Evaluate(p, it)
		iv.Features = []Feature{}
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.ItemID == it.ID {
					iv.Features = append(iv.Features, f)
				}
			}
		}
		v.Items = append(v.Items, iv)
	}
	return v
}

func (p *Project) gate(id string) *Step {
	for i := range p.Steps {
		if s := &p.Steps[i]; s.Kind == StepGate && s.ID == id {
			return s
		}
	}
	return nil
}

// kind returns the kind of a requirement, wherever it is.
func (p *Project) kind(id string) (string, bool) {
	for _, s := range p.Steps {
		for _, r := range s.Requirements {
			if r.ID == id {
				return r.Kind, true
			}
		}
	}
	for _, r := range p.Unassigned {
		if r.ID == id {
			return r.Kind, true
		}
	}
	return "", false
}

// take removes a requirement from wherever it is and returns it.
func (p *Project) take(id string) (Requirement, bool) {
	for si := range p.Steps {
		for ri, r := range p.Steps[si].Requirements {
			if r.ID == id {
				p.Steps[si].Requirements = slices.Delete(slices.Clone(p.Steps[si].Requirements), ri, ri+1)
				return r, true
			}
		}
	}
	for i, r := range p.Unassigned {
		if r.ID == id {
			p.Unassigned = slices.Delete(slices.Clone(p.Unassigned), i, i+1)
			return r, true
		}
	}
	return Requirement{}, false
}

// canRun reports whether the work of a gate or an action can be done on the runner.
func (p *Project) canRun(g *Step, runnerID string) bool {
	return p.canPlace(g, runnerID, "")
}

// canPlace reports whether a requirement of the given kind can be met on the
// runner when it is in gate g.
func (p *Project) canPlace(g *Step, runnerID, kind string) bool {
	for _, r := range p.Runners {
		if r.ID != runnerID {
			continue
		}
		switch {
		case g.Local && !r.Developer, !g.Local && r.Developer && !g.Developer:
			return false
		case kind == KindReview:
			return r.Reviews
		case kind == KindApproval:
			return !r.Developer
		}
		return true
	}
	return false
}

// advance lets every item through the gates it has met, as far as it gets.
// Local development is the exception: a change leaves it when its developer
// opens a pull request, not by itself.
func (p *Project) advance() {
	for i := range p.Items {
		it := &p.Items[i]
		for Evaluate(p, *it).State == StateReady && !p.gate(it.Gate).Local {
			// When GitHub will not merge, the change stays where it is and says why.
			if err := p.merge(it); err != nil {
				it.Problem = err.Error()
				break
			}
			it.Problem = ""
			p.pass(it)
		}
	}
}

// merge asks GitHub to merge an item's pull request, if merging is what
// happens behind the gate it is at.
func (p *Project) merge(it *Item) error {
	if p.forge == nil || it.Kind != "pr" {
		return nil
	}
	at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == it.Gate })
	for _, s := range p.Steps[at+1:] {
		if s.Kind == StepGate {
			break
		}
		if s.Merges {
			var n int
			if _, err := fmt.Sscanf(it.Ref, "#%d", &n); err != nil {
				return fmt.Errorf("%q has no pull request on GitHub", it.Title)
			}
			return p.forge.Merge(p.Repo, n)
		}
	}
	return nil
}

// number gives a change its pull request: a real one on GitHub when the
// project is a real repository, the next number otherwise.
func (p *Project) number(it *Item) error {
	if p.forge == nil {
		it.Ref = p.nextPullRequest()
		return nil
	}
	body := it.About
	for _, e := range p.Epics {
		for _, f := range e.Features {
			if f.ItemID == it.ID {
				body += "\n\nCloses " + f.Ref
			}
		}
	}
	n, err := p.forge.OpenPullRequest(p.Repo, it.Branch, it.Title, strings.TrimSpace(body))
	if err != nil {
		return err
	}
	it.Ref = fmt.Sprintf("#%d", n)
	return nil
}

func (p *Project) item(id string) (*Item, error) {
	for i := range p.Items {
		if p.Items[i].ID == id {
			return &p.Items[i], nil
		}
	}
	return nil, fmt.Errorf("change %q: %w", id, ErrNotFound)
}

// pass takes an item through the gate it is at: the actions behind the gate
// happen, and the item stops at the next gate, or is done if there is none.
func (p *Project) pass(it *Item) {
	at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == it.Gate })
	it.Gate, it.Results = "", map[string]Result{}
	// It has left the developer's machine.
	maps.DeleteFunc(p.Checkouts, func(_, id string) bool { return id == it.ID })
	for _, s := range p.Steps[at+1:] {
		switch {
		case s.Kind == StepGate:
			it.Gate = s.ID
			return
		case s.Kind != StepAction:
		case s.From != "": // the branch leaves its environment as a pull request
			it.Kind = "pr"
		case s.Builds:
			it.Kind, it.Ref = "release", p.nextVersion()
		case s.To != "" && it.Kind == "release":
			for i := range p.Steps {
				if p.Steps[i].Kind == StepEnvironment && p.Steps[i].ID == s.To {
					p.Steps[i].Version = it.Ref
				}
			}
		}
	}
}

func (p *Project) nextPullRequest() string {
	highest := 0
	for _, it := range p.Items {
		var n int
		if _, err := fmt.Sscanf(it.Ref, "#%d", &n); err == nil && n > highest {
			highest = n
		}
	}
	return fmt.Sprintf("#%d", highest+1)
}

// nextVersion is one patch above the highest version in use. Nobody picks a
// version by hand: builds are numbered in the order they are merged.
func (p *Project) nextVersion() string {
	var best [3]int
	consider := func(v string) {
		var n [3]int
		if _, err := fmt.Sscanf(v, "v%d.%d.%d", &n[0], &n[1], &n[2]); err == nil && slices.Compare(n[:], best[:]) > 0 {
			best = n
		}
	}
	for _, s := range p.Steps {
		consider(s.Version)
	}
	for _, it := range p.Items {
		consider(it.Ref)
	}
	return fmt.Sprintf("v%d.%d.%d", best[0], best[1], best[2]+1)
}

// Errors returned by the store.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
)

// Store keeps the projects in memory. It will be backed by a database later.
type Store struct {
	mu       sync.Mutex
	projects []*Project
	people   []Person
	nextID   int
	// Demo is true when the projects are made up and have no repository on GitHub.
	Demo bool
	// Forge is GitHub, when the projects are real repositories.
	Forge Forge
	// Path is the file everything is kept in between runs. Empty keeps nothing.
	Path string
}

// Person is someone who uses Sprintless. A developer can have several machines.
type Person struct {
	Name     string   `json:"name"`
	Machines []string `json:"machines"`
}

// People returns everyone, with their machines.
func (s *Store) People() []Person {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.people)
}

// AddMachine records that a machine is one of the person's. The sprintless
// tool does this when it is connected on a new machine.
func (s *Store) AddMachine(person, machine string) ([]Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return nil, fmt.Errorf("A machine needs a name: %w", ErrInvalid)
	}
	for i, p := range s.people {
		if p.Name != person {
			if slices.Contains(p.Machines, machine) {
				return nil, fmt.Errorf("%q is already %s's machine: %w", machine, p.Name, ErrInvalid)
			}
			continue
		}
		if !slices.Contains(p.Machines, machine) {
			s.people[i].Machines = append(slices.Clone(p.Machines), machine)
		}
		return slices.Clone(s.people), nil
	}
	return nil, fmt.Errorf("person %q: %w", person, ErrNotFound)
}

// owns reports whether the machine is one of the person's.
func (s *Store) owns(person, machine string) bool {
	return slices.ContainsFunc(s.people, func(p Person) bool { return p.Name == person && slices.Contains(p.Machines, machine) })
}

func (s *Store) project(id string) (*Project, error) {
	for _, p := range s.projects {
		if p.ID == id {
			p.forge = s.Forge
			return p, nil
		}
	}
	return nil, fmt.Errorf("project %q: %w", id, ErrNotFound)
}

// Projects returns every project, evaluated.
func (s *Store) Projects() []ProjectView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ProjectView, 0, len(s.projects))
	for _, p := range s.projects {
		out = append(out, p.view())
	}
	return out
}

// Move puts a requirement at the end of a gate, on the runner it will be met
// on there. An empty gateID takes the requirement out of the pipeline.
func (s *Store) Move(projectID, reqID, gateID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	var g *Step
	if gateID != "" {
		if g = p.gate(gateID); g == nil {
			return ProjectView{}, fmt.Errorf("gate %q: %w", gateID, ErrNotFound)
		}
	}
	kind, ok := p.kind(reqID)
	if !ok {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	if g != nil && !p.canPlace(g, runsOn, kind) {
		return ProjectView{}, fmt.Errorf("That cannot be on %q in the gate %q: %w", runsOn, g.Name, ErrInvalid)
	}
	if by := p.unmerged(reqID); g != nil && by != nil {
		return ProjectView{}, fmt.Errorf("That test only exists on the change %q. It can be put in a gate once the change is merged: %w", by.Title, ErrInvalid)
	}
	r, _ := p.take(reqID)
	if g != nil {
		r.RunsOn, r.AddedBy = runsOn, ""
		g.Requirements = append(slices.Clone(g.Requirements), r)
	} else {
		r.RunsOn = ""
		p.Unassigned = append(p.Unassigned, r)
	}
	p.advance()
	return p.view(), nil
}

// What is left of a name when it is made into a branch name.
var notBranchSafe = regexp.MustCompile(`[^a-z0-9]+`)

// Change is what a developer fills in to start a change.
type Change struct {
	Name     string   `json:"name"`
	About    string   `json:"about"`
	Owner    string   `json:"owner"`
	Machine  string   `json:"machine"`  // where it is started, and checked out
	Features []string `json:"features"` // feature IDs, all assigned to the owner
}

// Start begins a change: a branch named after it, checked out on the machine
// it was started on, covering features assigned to its owner and waiting at
// the local checks.
func (s *Store) Start(projectID string, c Change) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	name := strings.TrimSpace(c.Name)
	branch := strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if branch == "" {
		return ProjectView{}, fmt.Errorf("A change needs a name: %w", ErrInvalid)
	}
	if slices.ContainsFunc(p.Items, func(it Item) bool { return it.Ref == branch }) {
		return ProjectView{}, fmt.Errorf("There is already a change on the branch %q: %w", branch, ErrInvalid)
	}
	if !s.owns(c.Owner, c.Machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of %s's machines: %w", c.Machine, c.Owner, ErrInvalid)
	}
	local := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepGate && st.Local })
	if local < 0 {
		return ProjectView{}, fmt.Errorf("This pipeline has no local checks to start at: %w", ErrInvalid)
	}
	// Check every feature before taking any, so a refusal changes nothing.
	var features []*Feature
	for _, id := range c.Features {
		f := p.feature(id)
		switch {
		case f == nil:
			return ProjectView{}, fmt.Errorf("feature %q: %w", id, ErrNotFound)
		case f.ItemID != "" || f.Status == "done":
			return ProjectView{}, fmt.Errorf("%s %q is already done or part of another change: %w", f.Ref, f.Title, ErrInvalid)
		case f.Assignee != c.Owner:
			return ProjectView{}, fmt.Errorf("%s %q is not assigned to %s: %w", f.Ref, f.Title, c.Owner, ErrInvalid)
		}
		features = append(features, f)
	}
	s.nextID++
	it := Item{
		ID: fmt.Sprintf("change-%d", s.nextID), Kind: "branch", Title: name, Ref: branch, Branch: branch,
		Owner: c.Owner, About: strings.TrimSpace(c.About), Gate: p.Steps[local].ID, Results: map[string]Result{},
	}
	for _, f := range features {
		f.ItemID, f.Status = it.ID, "doing"
	}
	p.Items = append(p.Items, it)
	p.checkOut(c.Machine, it.ID)
	p.advance()
	return p.view(), nil
}

func (p *Project) checkOut(machine, itemID string) {
	if p.Checkouts == nil {
		p.Checkouts = map[string]string{}
	}
	p.Checkouts[machine] = itemID
}

// Checkout switches a developer's machine to another of their changes.
func (s *Store) Checkout(projectID, machine, itemID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == itemID })
	if i < 0 {
		return ProjectView{}, fmt.Errorf("change %q: %w", itemID, ErrNotFound)
	}
	it := p.Items[i]
	if g := p.gate(it.Gate); g == nil || !g.Local {
		return ProjectView{}, fmt.Errorf("%q is no longer a local change: %w", it.Title, ErrInvalid)
	}
	if !s.owns(it.Owner, machine) {
		return ProjectView{}, fmt.Errorf("%q is %s's change, and %q is not one of their machines: %w", it.Title, it.Owner, machine, ErrInvalid)
	}
	p.checkOut(machine, itemID)
	return p.view(), nil
}

func (p *Project) feature(id string) *Feature {
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			if p.Epics[e].Features[f].ID == id {
				return &p.Epics[e].Features[f]
			}
		}
	}
	return nil
}

// unmerged returns the change a requirement was added by, if that change has
// not been merged yet. Until then the suite is not on the main branch.
func (p *Project) unmerged(reqID string) *Item {
	for _, r := range p.Unassigned {
		if r.ID != reqID || r.AddedBy == "" {
			continue
		}
		for i := range p.Items {
			if it := &p.Items[i]; it.ID == r.AddedBy && it.Kind != "release" {
				return it
			}
		}
	}
	return nil
}

// Approve records a person's approval of an item at the gate it is waiting at.
func (s *Store) Approve(projectID, itemID, reqID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == itemID })
	if i < 0 {
		return ProjectView{}, fmt.Errorf("item %q: %w", itemID, ErrNotFound)
	}
	it := &p.Items[i]
	g := p.gate(it.Gate)
	if g == nil || !slices.ContainsFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID && r.Kind == KindApproval }) {
		return ProjectView{}, fmt.Errorf("%s is not waiting for that approval: %w", it.Ref, ErrInvalid)
	}
	if it.Results == nil {
		it.Results = map[string]Result{}
	}
	it.Results[reqID] = Result{Status: StatusPassed, Summary: "Approved"}
	p.advance()
	return p.view(), nil
}

// Place moves an action to the runner that will carry it out.
func (s *Store) Place(projectID, actionID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	for i := range p.Steps {
		a := &p.Steps[i]
		if a.Kind != StepAction || a.ID != actionID {
			continue
		}
		if a.Fixed && a.RunsOn != runsOn {
			return ProjectView{}, fmt.Errorf("%q can only happen where it is: %w", a.Name, ErrInvalid)
		}
		if !p.canRun(a, runsOn) {
			return ProjectView{}, fmt.Errorf("%q cannot be done on %q: %w", a.Name, runsOn, ErrInvalid)
		}
		a.RunsOn = runsOn
		return p.view(), nil
	}
	return ProjectView{}, fmt.Errorf("action %q: %w", actionID, ErrNotFound)
}

// A test is named after its make target.
var suiteName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Add creates a requirement outside the pipeline, ready to be put in a gate.
// Kind and Name are needed; Detail and Duration are optional.
func (s *Store) Add(projectID string, r Requirement) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	r = Requirement{
		Kind: r.Kind, Name: strings.TrimSpace(r.Name),
		Detail: strings.TrimSpace(r.Detail), Duration: strings.TrimSpace(r.Duration),
	}
	switch r.Kind {
	case KindSuite:
		if !suiteName.MatchString(r.Name) {
			return ProjectView{}, fmt.Errorf("A test is named after its make target, so use only lower-case letters, digits and dashes: %w", ErrInvalid)
		}
		if _, exists := p.kind(r.Name); exists {
			return ProjectView{}, fmt.Errorf("There is already a test called %q: %w", r.Name, ErrInvalid)
		}
		r.ID = r.Name
	case KindApproval, KindReview:
		if r.Name == "" {
			return ProjectView{}, fmt.Errorf("It needs a name: %w", ErrInvalid)
		}
		s.nextID++
		r.ID, r.Duration = fmt.Sprintf("new-%d", s.nextID), ""
	default:
		return ProjectView{}, fmt.Errorf("kind %q: %w", r.Kind, ErrInvalid)
	}
	p.Unassigned = append(p.Unassigned, r)
	return p.view(), nil
}

// Delete removes a requirement for good, wherever it is.
func (s *Store) Delete(projectID, reqID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if _, ok := p.take(reqID); !ok {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	p.advance()
	return p.view(), nil
}

// OpenPullRequest takes a change out of local development: its branch becomes
// a pull request and waits at the next gate. As a draft it can be looked at
// and tested there, but it is not merged until it is marked ready.
func (s *Store) OpenPullRequest(projectID, itemID string, draft bool) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(it.Gate)
	if g == nil || !g.Local {
		return ProjectView{}, fmt.Errorf("%q already has a pull request: %w", it.Title, ErrInvalid)
	}
	if v := Evaluate(p, *it); v.State != StateReady {
		var missing []string
		for _, c := range v.Checks {
			if c.Status != StatusPassed {
				missing = append(missing, c.Name)
			}
		}
		return ProjectView{}, fmt.Errorf("%q has not passed the checks before a pull request yet: %s: %w", it.Title, strings.Join(missing, ", "), ErrInvalid)
	}
	// A draft stays a Sprintless thing; anything else becomes a pull request on GitHub.
	if !draft {
		if err := p.number(it); err != nil {
			return ProjectView{}, err
		}
	}
	// Opening it pushes the branch, so the machine has nothing GitHub lacks.
	it.Draft, it.Unsynced = draft, ""
	p.pass(it)
	p.advance()
	return p.view(), nil
}

// Ready marks a draft pull request as ready to be merged.
func (s *Store) Ready(projectID, itemID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	if !it.Draft {
		return ProjectView{}, fmt.Errorf("%q is not a draft: %w", it.Title, ErrInvalid)
	}
	if err := p.number(it); err != nil {
		return ProjectView{}, err
	}
	it.Draft = false
	p.advance()
	return p.view(), nil
}

// Report records the outcome of one requirement for a change, as the runner
// doing the work reports it. Only what the change's gate asks for is taken.
func (s *Store) Report(projectID, itemID, reqID string, res Result) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(it.Gate)
	if g == nil || !slices.ContainsFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID }) {
		return ProjectView{}, fmt.Errorf("%q is not waiting for %q: %w", it.Title, reqID, ErrInvalid)
	}
	if !slices.Contains([]string{StatusPassed, StatusFailed, StatusRunning, StatusWaiting}, res.Status) {
		return ProjectView{}, fmt.Errorf("status %q: %w", res.Status, ErrInvalid)
	}
	if it.Results == nil {
		it.Results = map[string]Result{}
	}
	it.Results[reqID] = res
	p.advance()
	return p.view(), nil
}

// Sync records what a developer's machine has that the branch on GitHub does
// not. An empty text means the machine is clean.
func (s *Store) Sync(projectID, itemID, unsynced string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	if it.Kind != "branch" {
		return ProjectView{}, fmt.Errorf("%q is no longer a local change: %w", it.Title, ErrInvalid)
	}
	it.Unsynced = strings.TrimSpace(unsynced)
	return p.view(), nil
}
