package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// Purpose is one of the things a project is there for, in words: the high
// level that its requirements are held against. GitHub has no place for it,
// so it is kept in Sprintless.
type Purpose struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Icon string `json:"icon,omitempty"` // one of PurposeIcons
}

// PurposeIcons are the pictures a purpose can be given.
var PurposeIcons = []string{"leaf", "heart", "sun", "moon", "star", "compass", "anchor", "mountain", "wave", "flame", "feather", "home"}

// The most purposes a project has, and how long one is: they are read with
// every requirement that is held against them.
const (
	MaxPurposes    = 3
	MaxPurposeText = 600
)

// Fit says how well a requirement serves what its project is there for: 10
// is squarely within the purpose, 1 is scope creep. Claude gives it.
type Fit struct {
	Score int    `json:"score"`
	Why   string `json:"why,omitempty"`
	// What it was given for: the purposes and the requirement as they were.
	// When either is different, it is given again.
	Print string `json:"print,omitempty"`
}

// SetPurposes replaces what a project is there for. Anyone with access to
// the project can. A purpose without an ID is a new one.
func (s *Store) SetPurposes(projectID string, purposes []Purpose) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	// A project that had more from before can keep them or take some away.
	if len(purposes) > MaxPurposes && len(purposes) > len(p.Purposes) {
		return ProjectView{}, fmt.Errorf("A project has at most %d purposes: %w", MaxPurposes, ErrInvalid)
	}
	next := 1
	for _, old := range append(slices.Clone(p.Purposes), purposes...) {
		var n int
		if _, err := fmt.Sscanf(old.ID, "u-%d", &n); err == nil && n >= next {
			next = n + 1
		}
	}
	kept, seen := []Purpose{}, map[string]bool{}
	for _, u := range purposes {
		u.Text = strings.TrimSpace(u.Text)
		switch {
		case u.Text == "":
			return ProjectView{}, fmt.Errorf("A purpose is written out in words: %w", ErrInvalid)
		case len(u.Text) > MaxPurposeText:
			return ProjectView{}, fmt.Errorf("A purpose is at most %d characters: %w", MaxPurposeText, ErrInvalid)
		case u.Icon != "" && !slices.Contains(PurposeIcons, u.Icon):
			return ProjectView{}, fmt.Errorf("icon %q: %w", u.Icon, ErrInvalid)
		}
		if u.ID == "" || seen[u.ID] {
			u.ID = fmt.Sprintf("u-%d", next)
			next++
		}
		seen[u.ID] = true
		kept = append(kept, u)
	}
	defer s.save()
	p.Purposes = kept
	if len(kept) == 0 {
		p.Fits = nil // nothing to hold the requirements against
	}
	return p.view(), nil
}

// fitPrint is what a requirement's fit was given for.
func fitPrint(purposes []Purpose, f Feature) string {
	h := sha256.New()
	for _, u := range purposes {
		fmt.Fprintf(h, "%s\x00", u.Text)
	}
	fmt.Fprintf(h, "\x01%s\x00%s\x00%s", f.Title, f.Body, f.Type)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// FitAsk is a project whose requirements are to be held against its purpose.
type FitAsk struct {
	Project  string
	Name     string
	Purposes []Purpose
	Features []Feature
}

// FitsWanted returns, per project with a purpose, the open requirements that
// have not been held against it as they and it are now: at most so many of
// each project at a time.
func (s *Store) FitsWanted(most int) []FitAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var asks []FitAsk
	for _, p := range s.projects {
		if len(p.Purposes) == 0 {
			continue
		}
		ask := FitAsk{Project: p.ID, Name: p.Name, Purposes: slices.Clone(p.Purposes)}
		for _, f := range p.ranked() {
			if f.Status == "done" || p.Fits[f.Ref].Print == fitPrint(p.Purposes, *f) {
				continue
			}
			if ask.Features = append(ask.Features, *f); len(ask.Features) >= most {
				break
			}
		}
		if len(ask.Features) > 0 {
			asks = append(asks, ask)
		}
	}
	return asks
}

// SetFits keeps how well requirements serve their project's purpose, by the
// number of each requirement's issue, such as "#12". One that was given for
// a purpose or a requirement that has changed meanwhile is given again
// later, and so is not kept.
func (s *Store) SetFits(ask FitAsk, fits map[string]Fit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(ask.Project)
	if err != nil {
		return err
	}
	changed := false
	for _, was := range ask.Features {
		fit, ok := fits[was.Ref]
		now := p.feature(was.ID)
		if !ok || now == nil {
			continue
		}
		if fit.Print = fitPrint(ask.Purposes, was); fit.Print != fitPrint(p.Purposes, *now) {
			continue
		}
		fit.Score = min(max(fit.Score, 1), 10)
		if p.Fits == nil {
			p.Fits = map[string]Fit{}
		}
		p.Fits[was.Ref] = fit
		changed = true
	}
	if changed {
		s.save()
	}
	return nil
}

// featureByRef returns the requirement with the given issue number, such as "#12".
func (p *Project) featureByRef(ref string) *Feature {
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			if p.Epics[e].Features[f].Ref == ref {
				return &p.Epics[e].Features[f]
			}
		}
	}
	return nil
}
