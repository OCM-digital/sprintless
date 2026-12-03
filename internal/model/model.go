// Package model holds the pipeline: stages, the gates between them, the
// requirements on each gate, and the rule that decides whether something may
// pass a gate.
package model

import (
	"errors"
	"fmt"
	"sync"
)

// Where a test suite runs.
const (
	RunsOnLocal  = "local"
	RunsOnServer = "server"
	RunsOnGitHub = "github"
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

// Stage is a place code can be: a developer's machine, a pull request or an
// environment.
type Stage struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // local, pr or env
	Version string `json:"version,omitempty"`
	URL     string `json:"url,omitempty"`
}

// Requirement is one thing a gate demands.
type Requirement struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	RunsOn   string `json:"runsOn,omitempty"`   // suites only
	Detail   string `json:"detail,omitempty"`   // approver, or agent and model
	Duration string `json:"duration,omitempty"` // typical run time, suites only
}

// Gate sits between two stages.
type Gate struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	From         string        `json:"from"`
	To           string        `json:"to"`
	Requirements []Requirement `json:"requirements"`
}

// Result is the outcome of one requirement for one item.
type Result struct {
	Status  string
	Summary string
	Log     string
}

// Item is something moving through the pipeline: a working copy, a pull
// request or a release.
type Item struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"` // branch, pr or release
	Title   string            `json:"title"`
	Ref     string            `json:"ref"`
	Stage   string            `json:"stage"`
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

// ItemView is an item evaluated against the gate in front of it.
type ItemView struct {
	Item
	GateID string  `json:"gateId,omitempty"`
	State  string  `json:"state"`
	Checks []Check `json:"checks"`
}

// Project is one repository and its pipeline.
type Project struct {
	ID         string
	Name       string
	Repo       string
	Stages     []Stage
	Gates      []Gate
	Unassigned []Requirement // suites that exist but are in no gate
	Items      []Item
}

// ProjectView is what the website receives.
type ProjectView struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Repo       string        `json:"repo"`
	Stages     []Stage       `json:"stages"`
	Gates      []Gate        `json:"gates"`
	Unassigned []Requirement `json:"unassigned"`
	Items      []ItemView    `json:"items"`
}

// Evaluate decides where an item stands: which gate is in front of it and
// whether that gate lets it through.
func Evaluate(p *Project, it Item) ItemView {
	v := ItemView{Item: it, State: StateDone, Checks: []Check{}}
	for _, g := range p.Gates {
		if g.From != it.Stage {
			continue
		}
		v.GateID = g.ID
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
		break
	}
	return v
}

func (p *Project) view() ProjectView {
	v := ProjectView{
		ID: p.ID, Name: p.Name, Repo: p.Repo,
		Stages: p.Stages, Gates: p.Gates, Unassigned: p.Unassigned,
		Items: make([]ItemView, 0, len(p.Items)),
	}
	if v.Unassigned == nil {
		v.Unassigned = []Requirement{}
	}
	for _, it := range p.Items {
		v.Items = append(v.Items, Evaluate(p, it))
	}
	return v
}

func (p *Project) gate(id string) *Gate {
	for i := range p.Gates {
		if p.Gates[i].ID == id {
			return &p.Gates[i]
		}
	}
	return nil
}

// find returns a pointer to a requirement wherever it currently is.
func (p *Project) find(id string) *Requirement {
	for gi := range p.Gates {
		for ri := range p.Gates[gi].Requirements {
			if p.Gates[gi].Requirements[ri].ID == id {
				return &p.Gates[gi].Requirements[ri]
			}
		}
	}
	for i := range p.Unassigned {
		if p.Unassigned[i].ID == id {
			return &p.Unassigned[i]
		}
	}
	return nil
}

// take removes a requirement from wherever it is and returns it.
func (p *Project) take(id string) (Requirement, bool) {
	for gi := range p.Gates {
		reqs := p.Gates[gi].Requirements
		for ri, r := range reqs {
			if r.ID == id {
				p.Gates[gi].Requirements = append(reqs[:ri:ri], reqs[ri+1:]...)
				return r, true
			}
		}
	}
	for i, r := range p.Unassigned {
		if r.ID == id {
			p.Unassigned = append(p.Unassigned[:i:i], p.Unassigned[i+1:]...)
			return r, true
		}
	}
	return Requirement{}, false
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

// Move puts a requirement into a gate at the given position. An empty gateID
// takes a suite out of the pipeline; other kinds are removed. A negative or
// too large index means "at the end".
func (s *Store) Move(projectID, reqID, gateID string, index int) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	var g *Gate
	if gateID != "" {
		if g = p.gate(gateID); g == nil {
			return ProjectView{}, fmt.Errorf("gate %q: %w", gateID, ErrNotFound)
		}
	}
	r, ok := p.take(reqID)
	if !ok {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	if g == nil {
		if r.Kind == KindSuite {
			p.Unassigned = append(p.Unassigned, r)
		}
		return p.view(), nil
	}
	if index < 0 || index > len(g.Requirements) {
		index = len(g.Requirements)
	}
	reqs := make([]Requirement, 0, len(g.Requirements)+1)
	reqs = append(reqs, g.Requirements[:index]...)
	reqs = append(reqs, r)
	g.Requirements = append(reqs, g.Requirements[index:]...)
	return p.view(), nil
}

// SetRunsOn changes where a suite runs.
func (s *Store) SetRunsOn(projectID, reqID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if runsOn != RunsOnLocal && runsOn != RunsOnServer && runsOn != RunsOnGitHub {
		return ProjectView{}, fmt.Errorf("runs on %q: %w", runsOn, ErrInvalid)
	}
	r := p.find(reqID)
	if r == nil {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	if r.Kind != KindSuite {
		return ProjectView{}, fmt.Errorf("only test suites run somewhere: %w", ErrInvalid)
	}
	r.RunsOn = runsOn
	return p.view(), nil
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
	s.nextID++
	r := Requirement{ID: fmt.Sprintf("new-%d", s.nextID), Kind: kind}
	switch kind {
	case KindApproval:
		r.Name, r.Detail = "Approval", "Any maintainer"
	case KindReview:
		r.Name, r.Detail = "AI review", "Local model"
	default:
		return ProjectView{}, fmt.Errorf("kind %q: %w", kind, ErrInvalid)
	}
	g.Requirements = append(g.Requirements, r)
	return p.view(), nil
}
