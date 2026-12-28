package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// stored is what the file a store is kept in holds.
type stored struct {
	Projects     []*Project
	People       []Person
	NextID       int
	AnthropicKey string    `json:",omitempty"`
	Netlify      []Netlify `json:",omitempty"`
	BackupDays   int       `json:",omitempty"`
	ChangeTerm   string    `json:",omitempty"`
	// Only templates made for Sprintless can be started from.
	SprintlessTemplatesOnly bool `json:",omitempty"`
	// How many changes are shown running at a time; 0 is not set.
	PreviewMax int `json:",omitempty"`
	// Where the server's own setup is backed up to.
	SetupBackup SetupBackup `json:",omitzero"`
	// The token for Hetzner, and the expansion machines made with it.
	Hetzner    string      `json:",omitempty"`
	Expansions []Expansion `json:",omitempty"`
	// The key one website works with every project by, when there is one.
	Portal *Portal `json:",omitempty"`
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
	s.projects, s.people, s.nextID, s.anthropicKey, s.netlify = v.Projects, v.People, v.NextID, v.AnthropicKey, v.Netlify
	s.backupDays, s.changeTerm = v.BackupDays, v.ChangeTerm
	s.sprintlessOnly, s.previewMax, s.setupBackup = v.SprintlessTemplatesOnly, v.PreviewMax, v.SetupBackup
	s.hetzner, s.expansions = v.Hetzner, v.Expansions
	s.portal = v.Portal
	for _, p := range s.projects {
		p.withPreview()
		p.withFromZero()
		// The action that takes a change off the developer's machine was
		// called Open pull request before it was Submit pull request.
		for i := range p.Steps {
			if p.Steps[i].ID == "do-open-pr" && p.Steps[i].Name == "Open pull request" {
				p.Steps[i].Name = "Submit pull request"
			}
		}
		// Every project started on port 3000, where they were in each
		// other's way. Each has a port of its own now.
		s.ownLocalPort(p, false)
	}
	return s, nil
}

// save writes everything to the store's file. It is called with the lock held.
func (s *Store) save() {
	if s.Path == "" {
		return
	}
	data, err := json.MarshalIndent(stored{s.projects, s.people, s.nextID, s.anthropicKey, s.netlify, s.backupDays, s.changeTerm, s.sprintlessOnly, s.previewMax, s.setupBackup, s.hetzner, s.expansions, s.portal}, "", "  ")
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

// Repository is one the organization has on GitHub, project or not.
type Repository struct {
	Name     string `json:"name"`
	About    string `json:"about,omitempty"`
	Template bool   `json:"template,omitempty"` // new projects can be started from it
	// Sprintless is true for a template that carries TemplateTopic.
	Sprintless bool `json:"sprintless,omitempty"`
	// Readme is what a template says about itself, for whoever picks one.
	Readme string `json:"readme,omitempty"`
}

// readme is a repository's README and when GitHub was asked for it.
type readme struct {
	text string
	read time.Time
}

// How long a README is taken to still say the same, how much of a long one
// is passed on, and how much of it the front page gets to show its start.
const (
	readmeHolds = 5 * time.Minute
	readmeMost  = 60_000
	readmeShown = 4_000
)

// TemplateTopic is the topic a template repository carries on GitHub to say
// it is made for Sprintless: a project started from it answers to the make
// commands, so it can be worked on right away. Whoever looks after a template
// gives it the topic; Sprintless gives it to the one it brings itself.
const TemplateTopic = "sprintless-template"

// Snapshot is what GitHub says about one repository right now.
type Snapshot struct {
	ID       string // the repository's name, used in addresses
	Name     string
	Repo     string   // owner/name
	Members  []string // logins with access
	Commands []string // the targets in the Makefile on the main branch, the tests aside
	Suites   []string // the test-<name> targets there
	Tech     []string // what the files at the top of it say it is made of, as IDs of Techs
	Epics    []Epic   // issues with their sub-issues
	Merged   []string // pull requests that are merged, as "#12"
	// The commit each merged pull request became on the main branch.
	Commits map[string]string
	Closed  []string // pull requests that were closed without being merged
}

// missing returns the make commands every project answers to that the
// repository lacks.
func (r Snapshot) missing() []string {
	out := []string{}
	for _, c := range []string{"setup", "up"} {
		if !slices.Contains(r.Commands, c) {
			out = append(out, c)
		}
	}
	if len(r.Suites) == 0 {
		out = append(out, "test-<name>")
	}
	if !slices.Contains(r.Commands, "package") {
		out = append(out, "package")
	}
	return out
}

// ProjectIDs returns the repositories that are projects.
func (s *Store) ProjectIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.projects))
	for _, p := range s.projects {
		ids = append(ids, p.ID)
	}
	return ids
}

// Repositories returns what a project can be made of: the repositories that
// are not projects yet, and the templates a new one can be started from, each
// with what it says about itself.
func (s *Store) Repositories() (available, templates []Repository) {
	available, templates = s.repositories()
	if s.Forge == nil {
		return available, templates
	}
	// GitHub is asked without the lock held, for all of them at once.
	var wait sync.WaitGroup
	for i := range templates {
		wait.Go(func() { templates[i].Readme = s.readme(templates[i].Name) })
	}
	wait.Wait()
	return available, templates
}

// readme returns what a repository says about itself, from GitHub when it
// was not asked just now. A repository without a README, or one GitHub will
// not hand over, says nothing.
func (s *Store) readme(name string) string {
	s.mu.Lock()
	known, ok := s.readmes[name]
	s.mu.Unlock()
	if ok && time.Since(known.read) < readmeHolds {
		return known.text
	}
	text, err := s.Forge.Readme(name)
	if err != nil {
		// What was read earlier is better than nothing.
		return known.text
	}
	if len(text) > readmeMost {
		text = strings.ToValidUTF8(text[:readmeMost], "")
	}
	s.mu.Lock()
	if s.readmes == nil {
		s.readmes = map[string]readme{}
	}
	s.readmes[name] = readme{text, time.Now()}
	s.mu.Unlock()
	return text
}

// Readmes returns the start of what each of the projects says about itself
// in its README, for the front page to show. A project without one is left out.
func (s *Store) Readmes(projectIDs []string) map[string]string {
	out := map[string]string{}
	if s.Forge == nil {
		for _, id := range projectIDs {
			if text := demoReadmes[id]; text != "" {
				out[id] = text
			}
		}
		return out
	}
	texts := make([]string, len(projectIDs))
	var wait sync.WaitGroup
	for i, id := range projectIDs {
		wait.Go(func() { texts[i] = s.readme(id) })
	}
	wait.Wait()
	for i, id := range projectIDs {
		text := texts[i]
		if len(text) > readmeShown {
			text = strings.ToValidUTF8(text[:readmeShown], "")
		}
		if strings.TrimSpace(text) != "" {
			out[id] = text
		}
	}
	return out
}

func (s *Store) repositories() (available, templates []Repository) {
	s.mu.Lock()
	defer s.mu.Unlock()
	available, templates = []Repository{}, []Repository{}
	for _, r := range s.repos {
		if r.Template {
			// The others are not offered when only those made for Sprintless may be used.
			if r.Sprintless || !s.sprintlessOnly {
				templates = append(templates, r)
			}
		} else if _, err := s.project(r.Name); err != nil {
			available = append(available, r)
		}
	}
	// The ones made for Sprintless come first, each kind in GitHub's order.
	slices.SortStableFunc(templates, func(a, b Repository) int {
		switch {
		case a.Sprintless == b.Sprintless:
			return 0
		case a.Sprintless:
			return -1
		}
		return 1
	})
	return available, templates
}

// A repository's name on GitHub, as Sprintless makes them.
var repoName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// AddProject makes a repository in the organization a project. With a
// template, the repository is first made from it.
func (s *Store) AddProject(name, template string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Forge == nil {
		return ProjectView{}, fmt.Errorf("These projects are made up, so none can be added: %w", ErrInvalid)
	}
	name = strings.TrimSpace(name)
	if _, err := s.project(name); err == nil {
		return ProjectView{}, fmt.Errorf("%s is already a project: %w", name, ErrInvalid)
	}
	known := func(name string, template bool) bool {
		return slices.ContainsFunc(s.repos, func(r Repository) bool { return r.Name == name && r.Template == template })
	}
	if template == "" {
		if !known(name, false) {
			return ProjectView{}, fmt.Errorf("repository %q: %w", name, ErrNotFound)
		}
	} else {
		if !repoName.MatchString(name) {
			return ProjectView{}, fmt.Errorf("A project's name is written in small letters, digits and hyphens, such as customer-portal: %w", ErrInvalid)
		}
		if !known(template, true) {
			return ProjectView{}, fmt.Errorf("template %q: %w", template, ErrNotFound)
		}
		if s.sprintlessOnly && !slices.ContainsFunc(s.repos, func(r Repository) bool { return r.Name == template && r.Template && r.Sprintless }) {
			return ProjectView{}, fmt.Errorf("%s is not marked as made for Sprintless, and an administrator has said only such templates can be started from. A template is marked with the topic %s on GitHub: %w", template, TemplateTopic, ErrInvalid)
		}
		if known(name, false) || known(name, true) {
			return ProjectView{}, fmt.Errorf("There is already a repository called %s: %w", name, ErrInvalid)
		}
		if err := s.Forge.Create(name, template); err != nil {
			return ProjectView{}, err
		}
		s.repos = append(s.repos, Repository{Name: name})
	}
	snap, err := s.Forge.Snapshot(name)
	if err != nil {
		return ProjectView{}, err
	}
	p := newProject(name)
	p.forge = s.Forge
	s.ownLocalPort(p, true)
	if template != "" {
		// Remembered, so the project can be told when the template moves on.
		// Not knowing only means it is never told.
		if head, err := s.Forge.Head(template); err == nil && head != "" {
			p.Template, p.TemplateCommit, p.TemplateHead = template, head, head
		}
	}
	s.projects = append(s.projects, p)
	delete(s.removed, name)
	p.apply(snap)
	s.save()
	return p.view(), nil
}

// The ways a project is taken out of Sprintless.
const (
	// The repository is left exactly as it is on GitHub.
	RemoveOnly = "remove"
	// The repository is archived on GitHub first: kept, and read-only.
	RemoveArchive = "archive"
	// The repository is deleted on GitHub first, with everything in it.
	RemoveDelete = "delete"
)

// RemoveProject takes a project out of Sprintless: its pipeline, the changes
// in it with their results, its release log and the secrets of its
// environments. Nothing in the repository is touched by that, so its
// Makefile and its workflows stay as they are, and it can be added again.
// With RemoveArchive or RemoveDelete the repository is archived or deleted on
// GitHub first, and the project stays when GitHub refuses. Sites on Netlify
// are left as they are.
func (s *Store) RemoveProject(projectID, how string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Forge == nil {
		return fmt.Errorf("These projects are made up, so none can be removed: %w", ErrInvalid)
	}
	p, err := s.project(projectID)
	if err != nil {
		return err
	}
	// A machine made for the project would be left at Hetzner, still costing.
	if slices.ContainsFunc(s.expansions, func(e Expansion) bool { return e.Project == p.ID }) {
		return fmt.Errorf("%s has expansion machines. Remove them on the administration page first: %w", p.Name, ErrInvalid)
	}
	switch how {
	case RemoveOnly:
	case RemoveArchive:
		err = s.Forge.Archive(p.ID)
	case RemoveDelete:
		err = s.Forge.DeleteRepository(p.ID)
	default:
		return fmt.Errorf("%q is no way to remove a project: %w", how, ErrInvalid)
	}
	if err != nil {
		return err
	}
	for _, st := range p.Steps {
		if st.Kind == StepEnvironment {
			s.forgetSecrets(p, st.ID)
		}
	}
	s.projects = slices.DeleteFunc(s.projects, func(x *Project) bool { return x.ID == p.ID })
	if how != RemoveOnly {
		// It is no longer a repository a project can be made of.
		s.repos = slices.DeleteFunc(s.repos, func(r Repository) bool { return r.Name == p.ID })
	}
	if s.removed == nil {
		s.removed = map[string]bool{}
	}
	s.removed[p.ID] = true
	s.save()
	return nil
}

// Templates returns the templates that projects were started from.
func (s *Store) Templates() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, p := range s.projects {
		if p.Template != "" && !slices.Contains(out, p.Template) {
			out = append(out, p.Template)
		}
	}
	return out
}

// Untemplated returns the projects that are not known to be started from a
// template: added as repositories that were already there, or before
// Sprintless remembered such things.
func (s *Store) Untemplated() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, p := range s.projects {
		if p.Template == "" {
			out = append(out, p.ID)
		}
	}
	return out
}

// StartedFrom records the template a project was made from and the commit
// the template was at then, when the forge knows and Sprintless did not. The
// template has to be one made for Sprintless.
func (s *Store) StartedFrom(projectID, template, commit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil || p.Template != "" || template == "" || commit == "" {
		return
	}
	if !slices.ContainsFunc(s.repos, func(r Repository) bool { return r.Name == template && r.Template && r.Sprintless }) {
		return
	}
	p.Template, p.TemplateCommit = template, commit
	s.save()
}

// TemplateHeads records the latest commit of each template, so a project
// started from one shows when the template has changed since.
func (s *Store) TemplateHeads(heads map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, p := range s.projects {
		if head := heads[p.Template]; head != "" && head != p.TemplateHead {
			p.TemplateHead, changed = head, true
		}
	}
	if changed {
		s.save()
	}
}

// TemplateFile is one file the template has changed since the project last
// got everything from it.
type TemplateFile struct {
	Path string `json:"path"`
	What string `json:"what"` // added, changed or removed, in the template
	// Whether the project can take it as it is: "take" when the project has
	// not touched the file, "same" when it already has the change, and
	// "yours" when the project has changed the file too, so it is left alone.
	State string `json:"state"`
}

// TemplateUpdate is what a template has changed since a project last got
// everything from it.
type TemplateUpdate struct {
	Template string         `json:"template"`
	From     string         `json:"from"`
	To       string         `json:"to"`
	Files    []TemplateFile `json:"files"`

	main    string       // the project's commit it was compared with
	changes []FileChange // what taking it means
}

// templateUpdate compares the template then and now with the project. Files
// are told apart by their SHA, so nothing is fetched but three lists.
func (p *Project) templateUpdate(forge Forge) (TemplateUpdate, error) {
	u := TemplateUpdate{Template: p.Template, From: p.TemplateCommit, Files: []TemplateFile{}}
	if forge == nil || p.Template == "" || p.TemplateCommit == "" {
		return u, fmt.Errorf("%s was not started from a template by Sprintless: %w", p.Name, ErrInvalid)
	}
	var err error
	if u.To, err = forge.Head(p.Template); err != nil {
		return u, err
	}
	then, err := forge.Tree(p.Template, u.From)
	if err != nil {
		return u, fmt.Errorf("the template as it was when the project got it: %w", err)
	}
	now, err := forge.Tree(p.Template, u.To)
	if err != nil {
		return u, err
	}
	if u.main, err = forge.Head(p.ID); err != nil {
		return u, err
	}
	mine, err := forge.Tree(p.ID, u.main)
	if err != nil {
		return u, err
	}
	paths := slices.Collect(maps.Keys(now))
	for path := range then {
		if _, still := now[path]; !still {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	for _, path := range paths {
		was, had := then[path]
		is, has := now[path]
		own, there := mine[path]
		if had && has && was == is {
			continue
		}
		f := TemplateFile{Path: path, What: "changed", State: "yours"}
		switch {
		case !had:
			f.What = "added"
		case !has:
			f.What = "removed"
		}
		switch {
		case has && there && own == is, !has && !there:
			f.State = "same"
		case has && (!there && !had || there && had && own == was):
			f.State = "take"
			u.changes = append(u.changes, FileChange{Path: path, Mode: is.Mode, Had: own.SHA, From: is.SHA})
		case !has && there && own == was:
			f.State = "take"
			u.changes = append(u.changes, FileChange{Path: path, Remove: true, Had: own.SHA})
		}
		u.Files = append(u.Files, f)
	}
	return u, nil
}

// TemplateUpdate tells what the template a project was started from has
// changed since, and which of it the project can take as it is.
func (s *Store) TemplateUpdate(projectID string) (TemplateUpdate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return TemplateUpdate{}, err
	}
	return p.templateUpdate(s.Forge)
}

// TakeTemplateUpdate starts a change that brings a project what its template
// has changed: a branch with one commit, waiting at the local checks like any
// other change. A file the project has changed itself is left as it is and
// named in the change. From then on the project counts as having the template
// as it is now.
func (s *Store) TakeTemplateUpdate(projectID, owner string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	u, err := p.templateUpdate(s.Forge)
	if err != nil {
		return ProjectView{}, err
	}
	local := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepGate && st.Local })
	if local < 0 {
		return ProjectView{}, fmt.Errorf("This pipeline has no local checks to start at: %w", ErrInvalid)
	}
	defer s.save()
	var left []string
	for _, f := range u.Files {
		if f.State == "yours" {
			left = append(left, f.Path)
		}
	}
	if len(u.changes) == 0 {
		// Nothing to take: the project is as far as it gets by itself.
		p.TemplateCommit, p.TemplateHead = u.To, u.To
		return p.view(), nil
	}
	short := u.To
	if len(short) > 7 {
		short = short[:7]
	}
	branch := "template-update-" + short
	if slices.ContainsFunc(p.Items, func(it Item) bool { return it.Ref == branch }) {
		return ProjectView{}, fmt.Errorf("There is already a change on the branch %q: %w", branch, ErrInvalid)
	}
	for i := range u.changes {
		if c := &u.changes[i]; !c.Remove {
			if c.Data, err = s.Forge.Blob(u.Template, c.From); err != nil {
				return ProjectView{}, err
			}
		}
	}
	about := fmt.Sprintf("Brings over what the template %s has changed since this project last got everything from it.", u.Template)
	if len(left) > 0 {
		about += " Not brought over, because this project has changed them too: " + strings.Join(left, ", ") + "."
	}
	if err := s.Forge.CommitBranch(p.ID, branch, u.main, "Update from the template "+u.Template+"\n\n"+about, u.changes); err != nil {
		return ProjectView{}, err
	}
	s.nextID++
	p.Items = append(p.Items, Item{
		ID: fmt.Sprintf("change-%d", s.nextID), Kind: "branch", Title: "Update from the template", Ref: branch, Branch: branch,
		Owner: owner, About: about, Gate: p.Steps[local].ID, Results: map[string]Result{},
	})
	p.TemplateCommit, p.TemplateHead = u.To, u.To
	p.advance()
	return p.view(), nil
}

// Apply brings the store up to date with GitHub: who is in the organization,
// which repositories it has, and what the ones that are projects look like.
// A snapshot is only read for a project, so one for a repository the store
// does not know makes it a project. What Sprintless itself decides is left
// alone: the pipeline, what is in which gate, the changes and their results.
func (s *Store) Apply(people []string, all []Repository, repos []Snapshot) {
	s.sync(people, all, repos, func(id string) bool {
		return !slices.ContainsFunc(all, func(r Repository) bool { return r.Name == id })
	})
}

// ApplyAsked is Apply for a server that asked GitHub a while ago: a project only
// goes when its repository is named in gone, which GitHub has said for each
// by name. The list of repositories does not decide it. It was made before
// the snapshots were, which takes a while, and a project that was added in
// the meantime is not on it: it would be gone again the moment it was made.
func (s *Store) ApplyAsked(people []string, all []Repository, repos []Snapshot, gone []string) {
	s.sync(people, all, repos, func(id string) bool { return slices.Contains(gone, id) })
}

func (s *Store) sync(people []string, all []Repository, repos []Snapshot, gone func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	// A repository that was made here since the list was asked for is kept on it.
	for _, p := range s.projects {
		if !gone(p.ID) && !slices.ContainsFunc(all, func(r Repository) bool { return r.Name == p.ID }) {
			all = append(all, Repository{Name: p.ID})
		}
	}
	s.members, s.repos = people, all
	for _, login := range people {
		if !slices.ContainsFunc(s.people, func(p Person) bool { return p.Name == login }) {
			s.people = append(s.people, Person{Name: login, Machines: []string{}})
		}
	}
	// A repository that is gone takes its project with it.
	s.projects = slices.DeleteFunc(s.projects, func(p *Project) bool { return gone(p.ID) })
	for _, r := range repos {
		if !slices.ContainsFunc(all, func(a Repository) bool { return a.Name == r.ID }) {
			continue
		}
		p, err := s.project(r.ID)
		if err != nil && s.removed[r.ID] {
			// It was read before the project was taken out.
			continue
		}
		if err != nil {
			p = newProject(r.ID)
			p.forge = s.Forge
			s.ownLocalPort(p, true)
			s.projects = append(s.projects, p)
		}
		p.apply(r)
	}
}

// apply brings one project up to date with its repository.
func (p *Project) apply(r Snapshot) {
	p.Name, p.Repo, p.Members, p.Missing = r.Name, r.Repo, r.Members, r.missing()
	p.TechFound = r.Tech
	for _, name := range r.Suites {
		if _, known := p.kind(name); !known {
			p.Unassigned = append(p.Unassigned, Requirement{ID: name, Kind: KindSuite, Name: name})
		}
	}
	// Which change carries a task is something only Sprintless knows.
	// So is the order they are in.
	carried, ranks := map[string]string{}, map[string]int{}
	for _, e := range p.Epics {
		for _, f := range e.Features {
			if f.ItemID != "" {
				carried[f.ID] = f.ItemID
			}
			ranks[f.ID] = f.Rank
		}
	}
	p.Epics = r.Epics
	p.keepEpics()
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			ft := &p.Epics[e].Features[f]
			ft.Rank = ranks[ft.ID]
			if ft.ItemID = carried[ft.ID]; ft.ItemID != "" && ft.Status != "done" {
				ft.Status = "doing"
			}
		}
	}
	p.prioritize(p.ranked())
	for i := range p.Items {
		it := &p.Items[i]
		switch {
		case it.Kind != "pr" || it.Gate == "":
		case slices.Contains(r.Merged, it.Ref):
			// Merged on GitHub by hand: it is through the gate, and goes on
			// to whatever the pipeline has after the merge.
			it.Problem, it.Commit = "", r.Commits[it.Ref]
			p.pass(it)
		case slices.Contains(r.Closed, it.Ref):
			it.Problem = "The pull request was closed on GitHub without being merged."
		}
	}
	// A change that is through every gate is finished.
	p.Items = slices.DeleteFunc(p.Items, func(it Item) bool { return it.Gate == "" })
	maps.DeleteFunc(p.Checkouts, func(_, id string) bool {
		return !slices.ContainsFunc(p.Items, func(it Item) bool { return it.ID == id })
	})
	p.advance()
	p.Items = slices.DeleteFunc(p.Items, func(it Item) bool { return it.Gate == "" })
}

// Behind the gate before merge, a pull request gets a copy of the app of its
// own on the Sprintless server. A draft stays there to be looked at until it
// is marked ready; anything else goes on to be merged.
var (
	previewAction      = Step{ID: "deploy-preview", Kind: StepAction, Name: "Deploy preview", RunsOn: RunnerSprintless, Fixed: true, To: "preview"}
	previewEnvironment = Step{ID: "preview", Kind: StepEnvironment, Name: "Pull request preview", Detail: "Per pull request · Sprintless server"}
)

// withPreview gives a pipeline from before there were previews its preview,
// behind the gate before merge.
func (p *Project) withPreview() {
	if slices.ContainsFunc(p.Steps, func(s Step) bool { return s.ID == previewAction.ID || s.ID == previewEnvironment.ID }) {
		return
	}
	at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == "merge" })
	if at < 0 || at+1 >= len(p.Steps) || !p.Steps[at+1].Merges {
		return
	}
	p.Steps = slices.Insert(p.Steps, at+1, previewAction, previewEnvironment)
}

// FromZeroForAll says whether every project is given the check that it
// works from zero. It is only switched off where pipelines are tested bare.
var FromZeroForAll = true

// withFromZero gives a project, once, the check that it works from a fresh
// copy, among the checks while developing: what does not start from zero
// does not leave the developer's machine.
func (p *Project) withFromZero() {
	if p.FromZero || !FromZeroForAll {
		return
	}
	p.FromZero = true
	c, _ := CatalogEntry(CatalogFromZero)
	r := c.requirement()
	if _, has := p.kind(r.ID); has {
		return
	}
	r.RunsOn = RunnerDeveloper
	for i := range p.Steps {
		if p.Steps[i].Kind == StepGate && p.Steps[i].Local {
			p.Steps[i].Requirements = append(p.Steps[i].Requirements, r)
			return
		}
	}
}

// The ports a project's local server is given: a range few other programs
// are on, without the ones that some are.
const (
	localPortFirst = 4100
	localPorts     = 800
)

var localPortsOthersUse = []int{4200, 4321, 4443, 4444}

func localAddress(port int) string { return "localhost:" + strconv.Itoa(port) }

// localPort is the port a project's local server is given on a developer's
// machine: always the same for the project, and one that taken does not
// report as another project's. Port 3000, which everything starts on, always
// had something on it already, and two projects could not run side by side.
func localPort(id string, taken func(int) bool) int {
	h := fnv.New32a()
	h.Write([]byte(id))
	start := int(h.Sum32() % localPorts)
	for i := range localPorts {
		port := localPortFirst + (start+i)%localPorts
		if slices.Contains(localPortsOthersUse, port) || (taken != nil && taken(port)) {
			continue
		}
		return port
	}
	return localPortFirst + start
}

// ownLocalPort gives a project's local environment a port no other project
// here has, when it has the one every project used to start with or one
// that another project was given too.
func (s *Store) ownLocalPort(p *Project, always bool) {
	at := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepEnvironment && st.ID == "local" })
	if at < 0 {
		return
	}
	taken := func(port int) bool {
		return slices.ContainsFunc(s.projects, func(other *Project) bool {
			return other != p && slices.ContainsFunc(other.Steps, func(st Step) bool {
				return st.Kind == StepEnvironment && st.ID == "local" && st.URL == localAddress(port)
			})
		})
	}
	if always || p.Steps[at].URL == "localhost:3000" {
		p.Steps[at].URL = localAddress(localPort(p.ID, taken))
	}
}

// newProject is the pipeline a repository starts with: local development,
// a pull request and the merge. Where the software goes after that comes later.
func newProject(id string) *Project {
	p := newPipeline(id)
	p.withFromZero()
	return p
}

func newPipeline(id string) *Project {
	return &Project{
		ID: id,
		Runners: []Runner{
			{ID: RunnerGitHub, Name: "GitHub", Detail: "Paid per minute"},
			{ID: RunnerSprintless, Name: "Sprintless server", Detail: "Your own runner", Reviews: true},
			{ID: RunnerDeveloper, Name: "Developer's machine", Detail: "The sprintless CLI", Developer: true, Reviews: true},
		},
		Steps: []Step{
			{ID: "local", Kind: StepEnvironment, Name: "Local", URL: localAddress(localPort(id, nil))},
			{ID: "open-pr", Kind: StepGate, Name: "While developing", Local: true},
			{ID: "do-open-pr", Kind: StepAction, Name: "Submit pull request", RunsOn: RunnerGitHub, Fixed: true, From: "local", Developer: true},
			{ID: "merge", Kind: StepGate, Name: "Before merge"},
			previewAction, previewEnvironment,
			{ID: "do-merge", Kind: StepAction, Name: "Merge", RunsOn: RunnerGitHub, Fixed: true, Merges: true, Detail: "Squash into main"},
		},
		Checkouts: map[string]string{},
	}
}
