package model

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Job is a test a change waits for on a runner that is not a developer's
// machine: the Sprintless server, or GitHub.
type Job struct {
	Project string // the repository's name
	Repo    string // owner/name
	Item    string
	Title   string
	Branch  string
	// The commit on the main branch a change was merged as, once it is. From
	// then on that commit is what is tested, not the branch.
	Commit      string
	Requirement string
	Name        string // the test, as in make test-<name>
	Catalog     string // the test Sprintless comes with, if it is one
	Result      Result // how it went the last time, if it has run
}

// Jobs returns the tests that changes wait for on a runner, whether they have
// run or not: a change that has got new commits since is tested again.
func (s *Store) Jobs(runner string) []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Job
	for _, p := range s.projects {
		for _, it := range p.Items {
			g := p.gate(it.Gate)
			// What is merged is tested as the commit it became on the main
			// branch; before that, a change is tested on its branch.
			if g == nil || g.Local || it.Branch == "" && it.Commit == "" {
				continue
			}
			for _, r := range g.Requirements {
				if r.Kind != KindSuite || r.RunsOn != runner {
					continue
				}
				out = append(out, Job{
					Project: p.ID, Repo: p.Repo, Item: it.ID, Title: it.Title, Branch: it.Branch, Commit: it.Commit,
					Requirement: r.ID, Name: r.Name, Catalog: r.Catalog, Result: it.Results[r.ID],
				})
			}
		}
	}
	return out
}

// MoveBack takes a change that has been submitted back to local
// development, to be worked on before it is submitted again. Its pull
// request on GitHub is closed; the branch stays, and a new pull request is
// opened when it is submitted again.
func (s *Store) MoveBack(projectID, itemID string) (ProjectView, error) {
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
	local := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.Local })
	if it.Kind != "pr" || local < 0 {
		return ProjectView{}, fmt.Errorf("Only a change that has been submitted and is not merged yet can be moved back to development: %w", ErrInvalid)
	}
	var n int
	if _, err := fmt.Sscanf(it.Ref, "#%d", &n); err == nil && !it.Draft && p.forge != nil {
		if err := p.forge.ClosePullRequest(p.Repo, n); err != nil {
			return ProjectView{}, err
		}
	}
	it.Kind, it.Ref, it.Draft, it.Problem = "branch", it.Branch, false, ""
	it.Gate, it.Results = p.Steps[local].ID, map[string]Result{}
	p.advance()
	return p.view(), nil
}

// WorkflowRun is a run of a project's workflow on GitHub Actions.
type WorkflowRun struct {
	ID         int64
	Done       bool   // it has finished
	Passed     bool   // it finished and every job succeeded
	Conclusion string // how GitHub says it ended: success, failure, cancelled…
	URL        string // where it is followed on GitHub
}

// ErrNoWorkflow is for a project GitHub cannot run a test for, since it has
// no workflow to run it with.
var ErrNoWorkflow = errors.New("no workflow")

// DeleteChange throws a change that is still in local development away: its
// branch on GitHub is deleted, it is gone from Sprintless, and the
// requirements it covered can be taken up by another change. What a
// machine has of it that was never pushed is not touched. Only whoever owns
// it, or an administrator, may; by is who asks, empty on a server nobody
// signs in to.
func (s *Store) DeleteChange(projectID, itemID, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	at := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == itemID })
	if at < 0 {
		return ProjectView{}, fmt.Errorf("change %q: %w", itemID, ErrNotFound)
	}
	it := p.Items[at]
	admin := slices.ContainsFunc(s.people, func(x Person) bool { return x.Name == by && x.Admin })
	if by != "" && by != it.Owner && !admin {
		return ProjectView{}, fmt.Errorf("%q is %s's change. Only they or an administrator can delete it: %w", it.Title, it.Owner, ErrForbidden)
	}
	if g := p.gate(it.Gate); g == nil || !g.Local || it.Kind != "branch" {
		return ProjectView{}, fmt.Errorf("Only a change in development can be deleted. Move %q back to development first: %w", it.Title, ErrInvalid)
	}
	if p.forge != nil && it.Branch != "" {
		if err := p.forge.DeleteBranch(p.ID, it.Branch); err != nil {
			return ProjectView{}, err
		}
	}
	p.Items = slices.Delete(p.Items, at, at+1)
	maps.DeleteFunc(p.Checkouts, func(_, id string) bool { return id == itemID })
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			if ft := &p.Epics[e].Features[f]; ft.ItemID == itemID {
				ft.ItemID, ft.Status = "", "todo"
			}
		}
	}
	p.advance()
	return p.view(), nil
}

// PutDown leaves a developer's machine working on none of their changes:
// the sprintless tool takes the folder back to the main branch. by is who
// asks, empty on a server nobody signs in to.
func (s *Store) PutDown(projectID, machine, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if by != "" && !s.owns(by, machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of your machines: %w", machine, ErrInvalid)
	}
	delete(p.Checkouts, machine)
	return p.view(), nil
}
