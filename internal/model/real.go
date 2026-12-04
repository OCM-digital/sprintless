package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// stored is what the file a store is kept in holds.
type stored struct {
	Projects []*Project
	People   []Person
	NextID   int
}

// OpenStore returns a store for real repositories, with what the file at
// path remembers from earlier runs: pipelines, changes, results and machines.
func OpenStore(path string, forge Forge) (*Store, error) {
	s := &Store{Path: path, Forge: forge}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var v stored
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.projects, s.people, s.nextID = v.Projects, v.People, v.NextID
	return s, nil
}

// save writes everything to the store's file. It is called with the lock held.
func (s *Store) save() {
	if s.Path == "" {
		return
	}
	data, err := json.MarshalIndent(stored{s.projects, s.people, s.nextID}, "", "  ")
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(s.Path), 0o755); err == nil {
			// Written beside the file and moved over it, so a crash leaves the old one.
			if err = os.WriteFile(s.Path+".new", data, 0o600); err == nil {
				err = os.Rename(s.Path+".new", s.Path)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sprintless: could not save:", err)
	}
}

// Snapshot is what GitHub says about one repository right now.
type Snapshot struct {
	ID      string // the repository's name, used in addresses
	Name    string
	Repo    string   // owner/name
	Members []string // logins with access
	Suites  []string // the test-<name> targets in the Makefile on the main branch
	Epics   []Epic   // issues with their sub-issues
	Merged  []string // pull requests that are merged, as "#12"
	Closed  []string // pull requests that were closed without being merged
}

// Apply brings the store up to date with GitHub: repositories become
// projects, people with access their members, issues their tasks and Makefile
// targets their tests. What Sprintless itself decides is left alone: the
// pipeline, what is in which gate, the changes and their results.
func (s *Store) Apply(people []string, repos []Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	for _, login := range people {
		if !slices.ContainsFunc(s.people, func(p Person) bool { return p.Name == login }) {
			s.people = append(s.people, Person{Name: login, Machines: []string{}})
		}
	}
	// A repository that is gone takes its project with it.
	s.projects = slices.DeleteFunc(s.projects, func(p *Project) bool {
		return !slices.ContainsFunc(repos, func(r Snapshot) bool { return r.ID == p.ID })
	})
	for _, r := range repos {
		p, err := s.project(r.ID)
		if err != nil {
			p = newProject(r.ID)
			p.forge = s.Forge
			s.projects = append(s.projects, p)
		}
		p.Name, p.Repo, p.Members = r.Name, r.Repo, r.Members
		for _, name := range r.Suites {
			if _, known := p.kind(name); !known {
				p.Unassigned = append(p.Unassigned, Requirement{ID: name, Kind: KindSuite, Name: name})
			}
		}
		// Which change carries a task is something only Sprintless knows.
		carried := map[string]string{}
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.ItemID != "" {
					carried[f.ID] = f.ItemID
				}
			}
		}
		p.Epics = r.Epics
		for e := range p.Epics {
			for f := range p.Epics[e].Features {
				ft := &p.Epics[e].Features[f]
				if ft.ItemID = carried[ft.ID]; ft.ItemID != "" && ft.Status != "done" {
					ft.Status = "doing"
				}
			}
		}
		for i := range p.Items {
			it := &p.Items[i]
			switch {
			case it.Kind != "pr" || it.Gate == "":
			case slices.Contains(r.Merged, it.Ref):
				// Merged on GitHub, by Sprintless or by hand: it is through.
				it.Gate, it.Problem, it.Results = "", "", map[string]Result{}
			case slices.Contains(r.Closed, it.Ref):
				it.Problem = "The pull request was closed on GitHub without being merged."
			}
		}
		// A change that is merged is finished; so far nothing comes after.
		p.Items = slices.DeleteFunc(p.Items, func(it Item) bool { return it.Gate == "" })
		maps.DeleteFunc(p.Checkouts, func(_, id string) bool {
			return !slices.ContainsFunc(p.Items, func(it Item) bool { return it.ID == id })
		})
		p.advance()
		p.Items = slices.DeleteFunc(p.Items, func(it Item) bool { return it.Gate == "" })
	}
}

// newProject is the pipeline a repository starts with: local development,
// a pull request and the merge. Where the software goes after that comes later.
func newProject(id string) *Project {
	return &Project{
		ID: id,
		Runners: []Runner{
			{ID: RunnerGitHub, Name: "GitHub", Detail: "Paid per minute"},
			{ID: RunnerSprintless, Name: "Sprintless server", Detail: "Your own runner", Reviews: true},
			{ID: RunnerDeveloper, Name: "Developer's machine", Detail: "The sprintless CLI", Developer: true, Reviews: true},
		},
		Steps: []Step{
			{ID: "local", Kind: StepEnvironment, Name: "Local", URL: "localhost:3000"},
			{ID: "open-pr", Kind: StepGate, Name: "While developing", Local: true},
			{ID: "do-open-pr", Kind: StepAction, Name: "Open pull request", RunsOn: RunnerGitHub, Fixed: true, From: "local", Developer: true},
			{ID: "merge", Kind: StepGate, Name: "Before merge"},
			{ID: "do-merge", Kind: StepAction, Name: "Merge", RunsOn: RunnerGitHub, Fixed: true, Merges: true, Detail: "Squash into main"},
		},
		Checkouts: map[string]string{},
	}
}
