package model

import (
	"fmt"
	"slices"
	"time"
)

// Release is one time a change went out to an environment: what it was,
// when, whose it is and who let it through. A project keeps them per
// environment, so anyone can read afterwards what went out when.
type Release struct {
	ID          int    `json:"id"`
	Environment string `json:"environment"`
	ItemID      string `json:"itemId"`
	Title       string `json:"title"`           // what the change was called
	About       string `json:"about,omitempty"` // the developer's description of it
	Ref         string `json:"ref"`
	Commit      string `json:"commit,omitempty"`
	// Whose change it is, or who sent the main branch out.
	By string `json:"by,omitempty"`
	// The approvals the change was given on its way here, at every gate it
	// went through, and who gave each.
	Approved []Approved `json:"approved"`
	// The requirements the change covers, as "#12 Title".
	Covers []string `json:"covers"`
	// The other changes that went out with it: merged before it, and not
	// let through to this environment themselves yet. The commit that is
	// released holds them too.
	With []Along `json:"with"`
	// The environment had the change already, from a later one that went
	// out first. Now it is let through itself.
	Already bool      `json:"already,omitempty"`
	At      time.Time `json:"at"`
	// How it went from there, where Sprintless could follow it: one of the
	// Deploy states, when it was out or had failed, why it failed and where
	// the host shows the deploy.
	State   string     `json:"state,omitempty"`
	Out     *time.Time `json:"out,omitempty"`
	Problem string     `json:"problem,omitempty"`
	URL     string     `json:"url,omitempty"`
}

// Approved is an approval that was given, by whom and at which gate.
type Approved struct {
	Name string `json:"name"`
	By   string `json:"by,omitempty"`
	Gate string `json:"gate,omitempty"`
}

// Along is a change that went out with another.
type Along struct {
	Title string `json:"title"`
	Ref   string `json:"ref"`
	By    string `json:"by,omitempty"`
}

// ReleasesKept is how many releases a project remembers of each environment.
const ReleasesKept = 300

// mergedAt is when a change was merged, or the zero time when it is not
// known: it went through the gate before merge then.
func (it *Item) mergedAt() time.Time {
	for _, passage := range it.Journey {
		if passage.GateID == "merge" {
			return passage.At
		}
	}
	return time.Time{}
}

// released writes down that a change went out to an environment, and returns
// what it wrote. checks are those of the gate it is being let through, when
// that gate is not on its journey yet.
func (p *Project) released(it *Item, envID string, checks []Check, already bool) *Release {
	p.NextRelease++
	r := Release{
		ID: p.NextRelease, Environment: envID, ItemID: it.ID, Title: it.Title, About: it.About, Ref: it.Ref, Commit: it.Commit, By: it.Owner,
		Approved: []Approved{}, Covers: []string{}, With: []Along{}, Already: already, At: time.Now().UTC(),
	}
	if r.Commit != "" && it.Kind != "release" {
		r.Ref = short(r.Commit) // it goes by its commit from here on
	}
	approved := func(gate string, checks []Check) {
		for _, c := range checks {
			if c.Kind == KindApproval && c.Status == StatusPassed {
				r.Approved = append(r.Approved, Approved{Name: c.Name, By: c.By, Gate: gate})
			}
		}
	}
	for _, passage := range it.Journey {
		approved(passage.Name, passage.Checks)
	}
	if g := p.gate(it.Gate); g != nil && len(checks) > 0 {
		approved(g.Name, checks)
	}
	for _, e := range p.Epics {
		for _, f := range e.Features {
			if f.ItemID == it.ID {
				r.Covers = append(r.Covers, f.Ref+" "+f.Title)
			}
		}
	}
	// What was merged before it and still waits somewhere in front of the
	// environment is in the commit, and so goes out now.
	env := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepEnvironment && s.ID == envID })
	merged := it.mergedAt()
	for i := range p.Items {
		other := &p.Items[i]
		if already || other.ID == it.ID || other.Commit == "" || other.Gate == "" {
			continue
		}
		at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == other.Gate })
		if at < 0 || at > env {
			continue
		}
		if was := other.mergedAt(); !merged.IsZero() && (was.IsZero() || was.After(merged)) {
			continue
		}
		r.With = append(r.With, Along{Title: other.Title, Ref: other.Ref, By: other.Owner})
	}
	p.Releases = append(p.Releases, r)
	kept := 0
	for _, x := range p.Releases {
		if x.Environment == envID {
			kept++
		}
	}
	if kept > ReleasesKept {
		oldest := slices.IndexFunc(p.Releases, func(x Release) bool { return x.Environment == envID })
		p.Releases = slices.Delete(p.Releases, oldest, oldest+1)
	}
	return &p.Releases[len(p.Releases)-1]
}

// Releases returns what has gone out to an environment, the latest first.
func (s *Store) Releases(projectID, envID string) ([]Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	if _, err := p.environment(envID); err != nil {
		return nil, fmt.Errorf("environment %q: %w", envID, ErrNotFound)
	}
	out := []Release{}
	for i := len(p.Releases) - 1; i >= 0; i-- {
		if p.Releases[i].Environment == envID {
			out = append(out, p.Releases[i])
		}
	}
	return out, nil
}
