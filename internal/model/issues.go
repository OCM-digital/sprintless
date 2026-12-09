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
	// By is who wrote it. On GitHub the issue is made by the server, so the
	// issue says who asked for it.
	By string `json:"-"`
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
// Anyone with access to the project can. It is shown right away, among the
// ones that are not part of an epic.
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
	var f Feature
	if s.Forge != nil {
		if f, err = s.Forge.CreateIssue(p.ID, n); err != nil {
			return ProjectView{}, err
		}
	} else {
		f = p.demoIssue(n)
	}
	defer s.save()
	i := slices.IndexFunc(p.Epics, func(e Epic) bool { return e.ID == LooseEpic })
	if i < 0 {
		p.Epics = append(p.Epics, Epic{ID: LooseEpic, Title: "Not part of an epic"})
		i = len(p.Epics) - 1
	}
	p.Epics[i].Features = append(p.Epics[i].Features, f)
	return p.view(), nil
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
		ID: fmt.Sprintf("f-%d", next), Title: n.Title, Ref: fmt.Sprintf("#%d", next), Status: "todo",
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
