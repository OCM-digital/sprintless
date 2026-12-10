package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Label is one of a repository's labels on GitHub.
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color,omitempty"` // six hex digits, as GitHub gives it
}

// IssueOptions is what an issue in a repository can be given. Types and
// priorities belong to the organization; where it has none, there are none
// to pick.
type IssueOptions struct {
	Assignees  []string `json:"assignees"`
	Labels     []Label  `json:"labels"`
	Types      []string `json:"types"`
	Priorities []string `json:"priorities"` // the most pressing first
}

// NewIssue is a requirement someone writes in Sprintless. It becomes an issue
// in the project's repository on GitHub, which is where it lives from then on.
type NewIssue struct {
	Title     string   `json:"title"`
	Body      string   `json:"body"`
	Assignees []string `json:"assignees"`
	Labels    []string `json:"labels"`
	Type      string   `json:"type"`
	Priority  string   `json:"priority"`
	// Epic is the epic it is written under, as the epic's ID. Empty is none.
	Epic string `json:"epic"`
	// AsEpic makes it an epic itself: an issue that requirements are written under.
	AsEpic bool `json:"asEpic"`
	// Parent is the number of the issue that is the epic it goes under, for
	// GitHub, where it becomes a sub-issue of that issue.
	Parent int `json:"-"`
	// By is who wrote it. On GitHub the issue is made by the server, so the
	// issue says who asked for it.
	By string `json:"-"`
}

// IssueEdit is a requirement as someone has changed it in Sprintless: all of
// it, also what they left as it was.
type IssueEdit struct {
	NewIssue
	Done bool `json:"done"` // the issue is closed
	// What the issue was before, so GitHub is only told what is different.
	Was Feature `json:"-"`
}

// LooseEpic holds the issues that are not part of an epic.
const LooseEpic = "e-none"

// What a made-up project offers, since it has no repository to ask.
var demoOptions = IssueOptions{
	Labels: []Label{
		{Name: "bug", Color: "d73a4a"}, {Name: "enhancement", Color: "a2eeef"},
		{Name: "documentation", Color: "0075ca"}, {Name: "question", Color: "d876e3"},
	},
	Types:      []string{"Task", "Bug", "Feature"},
	Priorities: []string{"Urgent", "High", "Medium", "Low"},
}

// IssueOptions returns what a requirement in a project can be given: who it
// can be assigned to, its labels, and the types and priorities there are.
func (s *Store) IssueOptions(projectID string) (IssueOptions, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return IssueOptions{}, err
	}
	o := demoOptions
	if s.Forge != nil {
		if o, err = s.Forge.IssueOptions(p.ID); err != nil {
			return IssueOptions{}, err
		}
	}
	if s.Forge == nil || o.Assignees == nil {
		o.Assignees = slices.Clone(p.Members)
	}
	if o.Assignees == nil {
		o.Assignees = []string{}
	}
	if o.Labels == nil {
		o.Labels = []Label{}
	}
	if o.Types == nil {
		o.Types = []string{}
	}
	if o.Priorities == nil {
		o.Priorities = []string{}
	}
	return o, nil
}

// CreateIssue writes a requirement: an issue in the project's repository.
// Anyone with access to the project can. It is shown right away: under the
// epic it was written under, as an epic of its own, or among the ones that
// are not part of an epic.
func (s *Store) CreateIssue(projectID string, n NewIssue) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	n.Title, n.Body = strings.TrimSpace(n.Title), strings.TrimSpace(n.Body)
	n.Type, n.Priority = strings.TrimSpace(n.Type), strings.TrimSpace(n.Priority)
	if n.Title == "" {
		return ProjectView{}, fmt.Errorf("A requirement needs a title: %w", ErrInvalid)
	}
	under := -1
	if n.Epic != "" && !n.AsEpic {
		under = slices.IndexFunc(p.Epics, func(e Epic) bool { return e.ID == n.Epic && e.ID != LooseEpic })
		if under < 0 {
			return ProjectView{}, fmt.Errorf("epic %q: %w", n.Epic, ErrNotFound)
		}
		n.Parent, _ = strconv.Atoi(strings.TrimPrefix(p.Epics[under].Ref, "#"))
	}
	var f Feature
	if s.Forge != nil {
		if f, err = s.Forge.CreateIssue(p.ID, n); err != nil {
			return ProjectView{}, err
		}
	} else {
		f = p.demoIssue(n)
	}
	defer s.save()
	if under >= 0 {
		p.Epics[under].Features = append(p.Epics[under].Features, f)
		p.prioritize(p.ranked())
		return p.view(), nil
	}
	if n.AsEpic {
		// GitHub only knows an issue as an epic once it has sub-issues, so
		// until then Sprintless remembers that this one is.
		p.EpicRefs = append(p.EpicRefs, f.Ref)
		p.Epics = append(p.Epics, Epic{ID: "e-" + strings.TrimPrefix(f.Ref, "#"), Title: f.Title, Ref: f.Ref, Features: []Feature{}})
		p.orderEpics()
		return p.view(), nil
	}
	i := slices.IndexFunc(p.Epics, func(e Epic) bool { return e.ID == LooseEpic })
	if i < 0 {
		p.Epics = append(p.Epics, Epic{ID: LooseEpic, Title: "Not part of an epic"})
		i = len(p.Epics) - 1
	}
	p.Epics[i].Features = append(p.Epics[i].Features, f)
	p.prioritize(p.ranked())
	return p.view(), nil
}

// UpdateIssue changes a requirement: the issue in the project's repository.
// Anyone with access to the project can. Which change carries it and where
// it is in the order stay as they were.
func (s *Store) UpdateIssue(projectID, featureID string, e IssueEdit) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	f := p.feature(featureID)
	if f == nil {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", featureID, ErrNotFound)
	}
	e.Title, e.Body = strings.TrimSpace(e.Title), strings.TrimSpace(e.Body)
	e.Type, e.Priority = strings.TrimSpace(e.Type), strings.TrimSpace(e.Priority)
	if e.Title == "" {
		return ProjectView{}, fmt.Errorf("A requirement needs a title: %w", ErrInvalid)
	}
	var got Feature
	if s.Forge != nil {
		number, err := strconv.Atoi(strings.TrimPrefix(f.Ref, "#"))
		if err != nil {
			return ProjectView{}, fmt.Errorf("%q is not the number of an issue: %w", f.Ref, ErrInvalid)
		}
		e.Was = *f
		if got, err = s.Forge.UpdateIssue(p.ID, number, e); err != nil {
			return ProjectView{}, err
		}
	} else {
		got = p.demoIssue(e.NewIssue)
		if e.Done {
			got.Status = "done"
		}
	}
	defer s.save()
	got.ID, got.Ref, got.ItemID, got.Rank = f.ID, f.Ref, f.ItemID, f.Rank
	if got.ItemID != "" && got.Status != "done" {
		got.Status = "doing"
	}
	*f = got
	return p.view(), nil
}

// MoveIssue puts a requirement right before or right after another one in
// the order they are to be done in. With neither it goes last. The order
// runs across the whole project, so it holds in an epic and on the board.
func (s *Store) MoveIssue(projectID, featureID, before, after string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	order := p.ranked()
	at := func(id string) int {
		return slices.IndexFunc(order, func(f *Feature) bool { return f.ID == id })
	}
	i := at(featureID)
	if i < 0 {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", featureID, ErrNotFound)
	}
	moved := order[i]
	order = slices.Delete(order, i, i+1)
	to := len(order)
	if anchor := before + after; anchor != "" {
		if before != "" && after != "" || anchor == featureID {
			return ProjectView{}, fmt.Errorf("A requirement goes before or after one other: %w", ErrInvalid)
		}
		if to = at(anchor); to < 0 {
			return ProjectView{}, fmt.Errorf("requirement %q: %w", anchor, ErrNotFound)
		}
		if after != "" {
			to++
		}
	}
	defer s.save()
	p.prioritize(slices.Insert(order, to, moved))
	return p.view(), nil
}

// ranked returns the project's requirements in the order they are in: the
// placed ones first, then the rest as GitHub has them.
func (p *Project) ranked() []*Feature {
	var all []*Feature
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			all = append(all, &p.Epics[e].Features[f])
		}
	}
	slices.SortStableFunc(all, func(a, b *Feature) int { return byRank(a.Rank, b.Rank) })
	return all
}

// byRank compares two places in the order. One that is not placed is last.
func byRank(x, y int) int {
	switch {
	case x == y:
		return 0
	case x == 0:
		return 1
	case y == 0:
		return -1
	}
	return x - y
}

// prioritize makes an order the project's: every requirement gets its place
// in it, and every epic lists its own in that order.
func (p *Project) prioritize(order []*Feature) {
	for i, f := range order {
		f.Rank = i + 1
	}
	for e := range p.Epics {
		slices.SortStableFunc(p.Epics[e].Features, func(a, b Feature) int { return byRank(a.Rank, b.Rank) })
	}
}

// orderEpics puts the epics by their number, with what is part of none last.
func (p *Project) orderEpics() {
	number := func(e Epic) int {
		if e.ID == LooseEpic {
			return 1 << 30
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(e.Ref, "#"))
		return n
	}
	slices.SortStableFunc(p.Epics, func(a, b Epic) int { return number(a) - number(b) })
}

// keepEpics makes the issues that were written as epics in Sprintless epics
// again after GitHub has been read: there, one without sub-issues is an issue
// like any other. One that has got sub-issues, or is gone, is let go of.
func (p *Project) keepEpics() {
	kept := p.EpicRefs[:0]
	for _, ref := range p.EpicRefs {
		for e := range p.Epics {
			if p.Epics[e].ID != LooseEpic {
				continue
			}
			at := slices.IndexFunc(p.Epics[e].Features, func(f Feature) bool { return f.Ref == ref })
			if at < 0 {
				continue
			}
			f := p.Epics[e].Features[at]
			p.Epics[e].Features = slices.Delete(p.Epics[e].Features, at, at+1)
			p.Epics = append(p.Epics, Epic{ID: "e-" + strings.TrimPrefix(ref, "#"), Title: f.Title, Ref: ref, Features: []Feature{}})
			kept = append(kept, ref)
		}
	}
	p.EpicRefs = kept
	p.Epics = slices.DeleteFunc(p.Epics, func(e Epic) bool { return e.ID == LooseEpic && len(e.Features) == 0 })
	p.orderEpics()
}

// demoIssue is the issue a made-up project gets: the next number after the
// ones it has.
func (p *Project) demoIssue(n NewIssue) Feature {
	next := 1
	count := func(ref string) {
		if number, err := strconv.Atoi(strings.TrimPrefix(ref, "#")); err == nil && number >= next {
			next = number + 1
		}
	}
	for _, e := range p.Epics {
		count(e.Ref)
		for _, f := range e.Features {
			count(f.Ref)
		}
	}
	for _, it := range p.Items {
		count(it.Ref)
	}
	f := Feature{
		ID: fmt.Sprintf("f-%d", next), Title: n.Title, Ref: fmt.Sprintf("#%d", next), Status: "todo", Body: n.Body,
		Assignees: n.Assignees, Type: n.Type, Priority: n.Priority,
	}
	if len(n.Assignees) > 0 {
		f.Assignee = n.Assignees[0]
	}
	for _, name := range n.Labels {
		l := Label{Name: name}
		if i := slices.IndexFunc(demoOptions.Labels, func(d Label) bool { return d.Name == name }); i >= 0 {
			l = demoOptions.Labels[i]
		}
		f.Labels = append(f.Labels, l)
	}
	return f
}
