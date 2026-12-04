// Package model holds the pipeline and the rule that decides whether
// something may pass a gate.
//
// A pipeline is a row of steps of three kinds:
//
//   - an environment is a place the software lives (local, test, production)
//   - an action is something that happens (open pull request, merge, deploy)
//   - a gate stands in front of an action and lists what must be true first
//
// Environments do no work. The work is done by runners: every test in a gate
// and every action is carried out by one of them. The developer's machine can
// only be used by steps the developer is present at.
package model

import (
	"errors"
	"fmt"
	"slices"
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
type Requirement struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	RunsOn   string `json:"runsOn,omitempty"`   // runner ID, suites in a gate only
	Detail   string `json:"detail,omitempty"`   // approver, or agent and model
	Duration string `json:"duration,omitempty"` // typical run time, suites only
}

// Step is an environment, an action or a gate.
type Step struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	Name         string        `json:"name"`
	Version      string        `json:"version,omitempty"`      // environments
	URL          string        `json:"url,omitempty"`          // environments
	Developer    bool          `json:"developer,omitempty"`    // gates and actions: the developer is present
	Requirements []Requirement `json:"requirements,omitempty"` // gates
	RunsOn       string        `json:"runsOn,omitempty"`       // actions: the runner that carries it out
	Fixed        bool          `json:"fixed,omitempty"`        // actions: can only happen where it is
	From         string        `json:"from,omitempty"`         // actions: the environment the code comes from
	To           string        `json:"to,omitempty"`           // actions: the environment it delivers to
	Detail       string        `json:"detail,omitempty"`       // actions: how it is done; environments: a note
}

// Runner is a place that does work: it runs tests and carries out actions.
type Runner struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	Developer bool   `json:"developer,omitempty"` // only usable while the developer is present
}

// Result is the outcome of one requirement for one item.
type Result struct {
	Status  string
	Summary string
	Log     string
}

// Item is something waiting at a gate: a branch, a pull request or a release.
type Item struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"` // branch, pr or release
	Title   string            `json:"title"`
	Ref     string            `json:"ref"`
	Gate    string            `json:"gateId"`
	Results map[string]Result `json:"-"` // keyed by requirement ID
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
	State  string  `json:"state"`
	Checks []Check `json:"checks"`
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
	ID     string `json:"id"`
	Title  string `json:"title"`
	Ref    string `json:"ref"`
	Status string `json:"status"`           // todo, doing or done
	ItemID string `json:"itemId,omitempty"` // the branch, pull request or release carrying it
}

// Project is one repository and its pipeline.
type Project struct {
	ID         string
	Name       string
	Repo       string
	Runners    []Runner // drawn as layers, top to bottom
	Steps      []Step
	Unassigned []Requirement // suites that exist but are in no gate
	Items      []Item
	Epics      []Epic
}

// ProjectView is what the website receives.
type ProjectView struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Repo       string        `json:"repo"`
	Runners    []Runner      `json:"runners"`
	Steps      []Step        `json:"steps"`
	Unassigned []Requirement `json:"unassigned"`
	Items      []ItemView    `json:"items"`
	Epics      []Epic        `json:"epics"`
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
	default:
		v.State = StateReady
	}
	return v
}

func (p *Project) view() ProjectView {
	v := ProjectView{
		ID: p.ID, Name: p.Name, Repo: p.Repo,
		Runners: p.Runners, Steps: p.Steps, Unassigned: p.Unassigned,
		Items: make([]ItemView, 0, len(p.Items)),
		Epics: p.Epics,
	}
	if v.Epics == nil {
		v.Epics = []Epic{}
	}
	if v.Unassigned == nil {
		v.Unassigned = []Requirement{}
	}
	for _, it := range p.Items {
		v.Items = append(v.Items, Evaluate(p, it))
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
	for _, r := range p.Runners {
		if r.ID == runnerID {
			return g.Developer || !r.Developer
		}
	}
	return false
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
	nextID   int
}

func (s *Store) project(id string) (*Project, error) {
	for _, p := range s.projects {
		if p.ID == id {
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

// Move puts a requirement at the end of a gate. A suite also needs the runner
// it will run on there; other kinds ignore runsOn. An empty gateID takes a
// suite out of the pipeline; other kinds are removed.
func (s *Store) Move(projectID, reqID, gateID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if kind == KindSuite && g != nil && !p.canRun(g, runsOn) {
		return ProjectView{}, fmt.Errorf("tests in %q cannot run on %q: %w", g.Name, runsOn, ErrInvalid)
	}
	r, _ := p.take(reqID)
	if kind == KindSuite {
		r.RunsOn = runsOn
	}
	switch {
	case g != nil:
		g.Requirements = append(slices.Clone(g.Requirements), r)
	case kind == KindSuite:
		r.RunsOn = ""
		p.Unassigned = append(p.Unassigned, r)
	}
	return p.view(), nil
}

// Place moves an action to the runner that will carry it out.
func (s *Store) Place(projectID, actionID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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

// Add puts a new approval or AI review on a gate.
func (s *Store) Add(projectID, gateID, kind string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(gateID)
	if g == nil {
		return ProjectView{}, fmt.Errorf("gate %q: %w", gateID, ErrNotFound)
	}
	r := Requirement{Kind: kind}
	switch kind {
	case KindApproval:
		r.Name, r.Detail = "Approval", "Any maintainer"
	case KindReview:
		r.Name, r.Detail = "AI review", "Local model"
	default:
		return ProjectView{}, fmt.Errorf("kind %q: %w", kind, ErrInvalid)
	}
	s.nextID++
	r.ID = fmt.Sprintf("new-%d", s.nextID)
	g.Requirements = append(g.Requirements, r)
	return p.view(), nil
}
