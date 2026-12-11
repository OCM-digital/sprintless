package model

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A command is a Makefile target; a test is one called test-<name>.
var makeTarget = regexp.MustCompile(`(?m)^([a-z0-9][a-z0-9-]*):`)

// MakeTargets reads the targets of a Makefile: the commands, and the test
// suites, which are the targets called test-<name>.
func MakeTargets(makefile string) (commands, suites []string) {
	for _, m := range makeTarget.FindAllStringSubmatch(makefile, -1) {
		if suite, ok := strings.CutPrefix(m[1], "test-"); ok {
			suites = append(suites, suite)
		} else {
			commands = append(commands, m[1])
		}
	}
	return commands, suites
}

// The most files a suggestion changes, and the most one of them holds.
const (
	suggestedFilesMost = 20
	suggestedFileMost  = 200_000
)

// Source is a repository as it is read by whoever suggests how a project is
// made ready for Sprintless: its files at one commit of the main branch.
type Source struct {
	Project string
	Name    string
	Repo    string
	Missing []string // the make commands it lacks
	Commit  string
	Files   map[string]File

	forge Forge
}

// Paths returns the files the repository holds, in order.
func (r *Source) Paths() []string {
	paths := make([]string, 0, len(r.Files))
	for p := range r.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	return paths
}

// Read returns what a file in the repository holds.
func (r *Source) Read(file string) ([]byte, error) {
	f, ok := r.Files[file]
	if !ok {
		return nil, fmt.Errorf("there is no file %q: %w", file, ErrNotFound)
	}
	return r.forge.Blob(r.Project, f.SHA)
}

// Proposal is what is suggested to make a project ready: the files to add or
// replace, each with all it is to hold.
type Proposal struct {
	Summary string         `json:"summary"`
	Files   []ProposedFile `json:"files"`
	Notes   []string       `json:"notes"`
}

// ProposedFile is one file of a proposal.
type ProposedFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Why     string `json:"why"`
}

// Suggestion is a proposal held up against the repository: what each file
// holds now and what it would hold, for someone to read and approve.
type Suggestion struct {
	Commit  string          `json:"commit"` // the commit of the main branch it was made from
	Summary string          `json:"summary"`
	Notes   []string        `json:"notes"`
	Files   []SuggestedFile `json:"files"`
}

// SuggestedFile is one file a suggestion adds or changes.
type SuggestedFile struct {
	Path   string `json:"path"`
	Why    string `json:"why"`
	New    bool   `json:"new"`
	Before string `json:"before"`
	After  string `json:"after"`

	had File
}

// Suggestion holds a proposal up against the repository and says no to one
// that cannot be committed, or that leaves the project as unready as it was.
func (r *Source) Suggestion(p Proposal) (Suggestion, error) {
	s := Suggestion{Commit: r.Commit, Summary: strings.TrimSpace(p.Summary), Notes: []string{}, Files: []SuggestedFile{}}
	for _, n := range p.Notes {
		if n = strings.TrimSpace(n); n != "" {
			s.Notes = append(s.Notes, n)
		}
	}
	if len(p.Files) > suggestedFilesMost {
		return s, fmt.Errorf("it changes %d files, and %d is the most: %w", len(p.Files), suggestedFilesMost, ErrInvalid)
	}
	makefile, hasMakefile := "", false
	for _, f := range p.Files {
		name := f.Path
		switch {
		case name == "" || name != path.Clean(name) || path.IsAbs(name) || strings.Contains(name, `\`) || name == ".." || strings.HasPrefix(name, "../"):
			return s, fmt.Errorf("%q is not a path inside the repository: %w", name, ErrInvalid)
		case name == ".git" || strings.HasPrefix(name, ".git/"):
			return s, fmt.Errorf("%q is git's own: %w", name, ErrInvalid)
		case slices.ContainsFunc(s.Files, func(o SuggestedFile) bool { return o.Path == name }) || name == "Makefile" && hasMakefile:
			return s, fmt.Errorf("%q is in it twice: %w", name, ErrInvalid)
		case len(f.Content) > suggestedFileMost:
			return s, fmt.Errorf("%q is %d characters, and %d is the most: %w", name, len(f.Content), suggestedFileMost, ErrInvalid)
		case !utf8.ValidString(f.Content):
			return s, fmt.Errorf("%q is not text: %w", name, ErrInvalid)
		}
		// A folder cannot become a file, nor a file a folder.
		for other := range r.Files {
			if strings.HasPrefix(other, name+"/") || strings.HasPrefix(name, other+"/") {
				return s, fmt.Errorf("%q is in the way of %q, which the repository has: %w", name, other, ErrInvalid)
			}
		}
		if name == "Makefile" {
			makefile, hasMakefile = f.Content, true
		}
		out := SuggestedFile{Path: name, Why: strings.TrimSpace(f.Why), After: f.Content, New: true}
		if had, ok := r.Files[name]; ok {
			before, err := r.Read(name)
			if err != nil {
				return s, err
			}
			if !utf8.Valid(before) {
				return s, fmt.Errorf("%q is not text in the repository, so it is not replaced: %w", name, ErrInvalid)
			}
			if bytes.Equal(before, []byte(f.Content)) {
				continue
			}
			out.New, out.Before, out.had = false, string(before), had
		}
		s.Files = append(s.Files, out)
	}
	if !hasMakefile {
		if _, ok := r.Files["Makefile"]; ok {
			before, err := r.Read("Makefile")
			if err != nil {
				return s, err
			}
			makefile = string(before)
		}
	}
	commands, suites := MakeTargets(makefile)
	if missing := (Snapshot{Commands: commands, Suites: suites}).missing(); len(missing) > 0 {
		return s, fmt.Errorf("the Makefile at the top of the repository would still lack: %s: %w", strings.Join(missing, ", "), ErrInvalid)
	}
	if len(s.Files) == 0 {
		return s, fmt.Errorf("it changes nothing: %w", ErrInvalid)
	}
	return s, nil
}

// changes returns the commit a suggestion is.
func (s Suggestion) changes() []FileChange {
	out := make([]FileChange, 0, len(s.Files))
	for _, f := range s.Files {
		mode := f.had.Mode
		if mode == "" {
			mode = "100644"
		}
		out = append(out, FileChange{Path: f.Path, Mode: mode, Data: []byte(f.After), Had: f.had.SHA})
	}
	return out
}

// unready returns a project that lacks make commands and has a repository.
// It is called with the lock held.
func (s *Store) unready(projectID string) (*Project, error) {
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	if s.Forge == nil {
		return nil, fmt.Errorf("These projects are made up and have no repository to change: %w", ErrInvalid)
	}
	if len(p.Missing) == 0 {
		return nil, fmt.Errorf("%s has every make command Sprintless asks for already: %w", p.Name, ErrInvalid)
	}
	return p, nil
}

// CompatibilitySource returns the repository of a project that is not ready
// for Sprintless, as it is on its main branch right now.
func (s *Store) CompatibilitySource(projectID string) (*Source, error) {
	s.mu.Lock()
	p, err := s.unready(projectID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	src := &Source{Project: p.ID, Name: p.Name, Repo: p.Repo, Missing: slices.Clone(p.Missing), forge: s.Forge}
	s.mu.Unlock()
	// GitHub is asked without the lock held.
	if src.Commit, err = src.forge.Head(src.Project); err != nil {
		return nil, fmt.Errorf("the main branch of %s could not be read. A repository with no commits has nothing to go by: %w", src.Repo, err)
	}
	if src.Files, err = src.forge.Tree(src.Project, src.Commit); err != nil {
		return nil, err
	}
	return src, nil
}

// ApproveCompatibility commits a suggestion someone has read and approved to
// the project's main branch, and looks at the repository again, so the
// project opens when it has every make command.
func (s *Store) ApproveCompatibility(projectID string, sug Suggestion, by string) (ProjectView, error) {
	s.mu.Lock()
	p, err := s.unready(projectID)
	forge := s.Forge
	s.mu.Unlock()
	if err != nil {
		return ProjectView{}, err
	}
	head, err := forge.Head(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if head != sug.Commit {
		return ProjectView{}, fmt.Errorf("The main branch of %s has changed since this was suggested. Ask for a new suggestion: %w", p.Repo, ErrInvalid)
	}
	message := "Add the make commands Sprintless asks for\n\n" + sug.Summary + "\n\nSuggested by Claude"
	if by != "" {
		message += " and approved by " + by
	}
	message += " in Sprintless."
	if err := forge.Commit(projectID, head, message, sug.changes()); err != nil {
		return ProjectView{}, fmt.Errorf("The commit could not be made on the main branch of %s: %w", p.Repo, err)
	}
	snap, snapErr := forge.Snapshot(projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, err = s.project(projectID); err != nil {
		return ProjectView{}, err
	}
	// When GitHub cannot be asked just now, the next round tells.
	if snapErr == nil {
		p.apply(snap)
		s.save()
	}
	return p.view(), nil
}
