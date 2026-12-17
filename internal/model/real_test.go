package model

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeForge struct {
	opened  []string
	created []string
	read    []string
	heads   map[string]string          // each repository's latest commit
	trees   map[string]map[string]File // the files of name@commit
	branch  string                     // the branch that was made
	changes []FileChange
	merged  []int
	closed  []int
	deleted []string
	// The repositories that were archived, and deleted, on GitHub.
	archived []string
	removed  []string
	issues   []NewIssue
	edits    []IssueEdit
	refuse   error
	// The branches environments are deployed from: made, and moved.
	branches []string
	moved    []string
	ahead    bool // the branch already has what it is moved to
	// Branches that are not on GitHub, and branches with nothing main lacks.
	unpushed, unchanged []string
}

// Ahead finds one commit on every branch but those in unpushed and unchanged.
func (f *fakeForge) Ahead(repo, branch string) (int, bool, error) {
	if slices.Contains(f.unpushed, branch) {
		return 0, false, nil
	}
	if slices.Contains(f.unchanged, branch) {
		return 0, true, nil
	}
	return 1, true, nil
}

func (f *fakeForge) OpenPullRequest(repo, branch, title, body string) (int, error) {
	if f.refuse != nil {
		return 0, f.refuse
	}
	f.opened = append(f.opened, repo+" "+branch+" "+title+" | "+body)
	return 6 + len(f.opened), nil
}

func (f *fakeForge) ClosePullRequest(repo string, number int) error {
	f.closed = append(f.closed, number)
	return f.refuse
}

func (f *fakeForge) DeleteBranch(name, branch string) error {
	f.deleted = append(f.deleted, name+" "+branch)
	return f.refuse
}

func (f *fakeForge) Archive(name string) error {
	if f.refuse == nil {
		f.archived = append(f.archived, name)
	}
	return f.refuse
}

func (f *fakeForge) DeleteRepository(name string) error {
	if f.refuse == nil {
		f.removed = append(f.removed, name)
	}
	return f.refuse
}

func (f *fakeForge) Snapshot(name string) (Snapshot, error) {
	if f.refuse != nil {
		return Snapshot{}, f.refuse
	}
	// A repository made from a template has what the template has.
	snap := Snapshot{ID: name, Name: name, Repo: "org/" + name, Members: []string{"anna"}}
	if slices.Contains(f.created, name) {
		snap.Commands, snap.Suites = []string{"setup", "up", "package"}, []string{"unit"}
	}
	return snap, nil
}

func (f *fakeForge) Head(name string) (string, error) { return f.heads[name], f.refuse }

func (f *fakeForge) Tree(name, commit string) (map[string]File, error) {
	return f.trees[name+"@"+commit], f.refuse
}

func (f *fakeForge) Blob(name, sha string) ([]byte, error) {
	return []byte("what " + sha + " holds"), f.refuse
}

func (f *fakeForge) Commit(name, from, message string, changes []FileChange) error {
	f.branch, f.changes = name+" main from "+from, changes
	return f.refuse
}

func (f *fakeForge) Organization() string { return "org" }

func (f *fakeForge) CommitBranch(name, branch, from, message string, changes []FileChange) error {
	f.branch, f.changes = name+" "+branch+" from "+from, changes
	return f.refuse
}

func (f *fakeForge) Readme(name string) (string, error) {
	f.read = append(f.read, name)
	return "# Start here\n", f.refuse
}

func (f *fakeForge) Create(name, template string) error {
	f.created = append(f.created, name)
	return f.refuse
}

func (f *fakeForge) IssueOptions(name string) (IssueOptions, error) {
	return IssueOptions{Assignees: []string{"anna"}, Labels: []Label{{Name: "bug", Color: "d73a4a"}}, Types: []string{"Bug", "Feature"}, Priorities: []string{"High", "Low"}}, f.refuse
}

func (f *fakeForge) CreateIssue(name string, issue NewIssue) (Feature, error) {
	if f.refuse != nil {
		return Feature{}, f.refuse
	}
	f.issues = append(f.issues, issue)
	return Feature{ID: "f-9", Title: issue.Title, Ref: "#9", Status: "todo", Assignees: issue.Assignees, Type: issue.Type, Priority: issue.Priority}, nil
}

func (f *fakeForge) UpdateIssue(name string, number int, e IssueEdit) (Feature, error) {
	if f.refuse != nil {
		return Feature{}, f.refuse
	}
	f.edits = append(f.edits, e)
	got := Feature{ID: fmt.Sprintf("f-%d", number), Title: e.Title, Ref: fmt.Sprintf("#%d", number), Status: "todo", Body: e.Body, Assignees: e.Assignees, Type: e.Type, Priority: e.Priority}
	if e.Done {
		got.Status = "done"
	}
	return got, nil
}

func (f *fakeForge) Merge(repo string, number int) (string, error) {
	if f.refuse != nil {
		return "", f.refuse
	}
	f.merged = append(f.merged, number)
	return fmt.Sprintf("c0ffee%02d00000000", number), nil
}

func (f *fakeForge) EnsureBranch(name, branch string) (string, error) {
	if f.refuse != nil {
		return "", f.refuse
	}
	f.branches = append(f.branches, name+" "+branch)
	return "0ld0ld0ld0ld", nil
}

func (f *fakeForge) Branches(name string) ([]string, string, error) {
	if f.refuse != nil {
		return nil, "", f.refuse
	}
	names := []string{"main"}
	for _, b := range f.branches {
		if repo, branch, _ := strings.Cut(b, " "); repo == name {
			names = append(names, branch)
		}
	}
	return names, "main", nil
}

func (f *fakeForge) MoveBranch(name, branch, commit string) (bool, error) {
	if f.refuse != nil {
		return false, f.refuse
	}
	f.moved = append(f.moved, name+" "+branch+" to "+commit)
	return !f.ahead, nil
}

// A repository on GitHub becomes a project. A draft stays in Sprintless; a
// ready change becomes a pull request and is merged when its gate is met.
// What Sprintless decides is still there after a restart.
func TestRealRepository(t *testing.T) {
	forge := &fakeForge{}
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := OpenStore(path, forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{
		ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"unit", "e2e"}, Commands: []string{"setup", "up", "package"},
		Epics: []Epic{{ID: "e-1", Title: "Wishlist", Ref: "#1", Features: []Feature{
			{ID: "f-2", Title: "Wishlist page", Ref: "#2", Status: "todo", Assignee: "anna"},
		}}},
	}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap}) // asking twice adds nothing twice
	if p := s.Projects()[0]; len(s.Projects()) != 1 || len(p.Unassigned) != 2 || len(s.People()) != 1 {
		t.Fatalf("after reading GitHub: %d projects, %d tests, %d people", len(s.Projects()), len(p.Unassigned), len(s.People()))
	}
	if _, err := s.AddMachine("anna", "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move("webshop", "unit", "open-pr", RunnerDeveloper); err != nil {
		t.Fatal(err)
	}
	v, err := s.Start("webshop", Change{Name: "Wishlist page", About: "Save products.", Owner: "anna", Machine: "laptop", Features: []string{"f-2"}})
	if err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if _, err := s.Report("webshop", id, "unit", Result{Status: StatusPassed}); err != nil {
		t.Fatal(err)
	}

	// Stopped and started again, it is all still there.
	if s, err = OpenStore(path, forge); err != nil {
		t.Fatal(err)
	}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if got := item(t, s.Projects()[0], id); got.State != StateReady || got.Features[0].Status != "doing" || !s.owns("anna", "laptop") {
		t.Fatalf("after a restart: %+v (%s), features %+v", got.Item, got.State, got.Features)
	}

	// Nothing is submitted until something is changed and on GitHub, as a
	// draft or not, and GitHub is not asked to open anything.
	forge.unpushed = []string{"wishlist-page"}
	for _, draft := range []bool{true, false} {
		if _, err := s.OpenPullRequest("webshop", id, draft); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "has no changes to submit yet") {
			t.Errorf("with nothing on GitHub, draft %v: %v", draft, err)
		}
	}
	forge.unpushed, forge.unchanged = nil, []string{"wishlist-page"}
	if _, err := s.OpenPullRequest("webshop", id, false); !errors.Is(err, ErrInvalid) || len(forge.opened) != 0 {
		t.Errorf("with nothing changed: %v, GitHub was asked %v", err, forge.opened)
	}
	forge.unchanged = nil

	// A draft does not reach GitHub.
	v, err = s.OpenPullRequest("webshop", id, true)
	if err != nil || len(forge.opened) != 0 {
		t.Fatalf("draft: %v, GitHub was asked %v", err, forge.opened)
	}
	if got := item(t, v, id); got.Ref != "wishlist-page" || got.Gate != "merge" || !got.Draft {
		t.Errorf("draft = %+v", got.Item)
	}

	// GitHub refusing leaves it a draft, with the reason given to the user.
	forge.refuse = errors.New("no commits")
	if _, err := s.Ready("webshop", id); err == nil || !item(t, s.Projects()[0], id).Draft {
		t.Errorf("a refused pull request: err = %v", err)
	}
	forge.refuse = nil

	// Ready: a pull request on GitHub, merged at once as the gate asks for nothing.
	if _, err = s.Ready("webshop", id); err != nil {
		t.Fatal(err)
	}
	if len(forge.opened) != 1 || forge.opened[0] != "org/webshop wishlist-page Wishlist page | Save products.\n\nCloses #2" {
		t.Errorf("opened %q", forge.opened)
	}
	if len(forge.merged) != 1 || forge.merged[0] != 7 {
		t.Errorf("merged %v, want pull request 7", forge.merged)
	}
	// GitHub closes the task; the change is finished and gone from the pipeline.
	snap.Merged = []string{"#7"}
	snap.Epics[0].Features[0].Status = "done"
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if p := s.Projects()[0]; len(p.Items) != 0 || p.Epics[0].Features[0].Status != "done" {
		t.Errorf("after the merge: items %+v, task %+v", p.Items, p.Epics[0].Features[0])
	}
}

// A repository is only a project once it is added. One that lacks the make
// commands every project answers to is there, but no change can be started.
func TestAddProject(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Apply([]string{"anna"}, []Repository{{Name: "intranet"}, {Name: "starter", Template: true}}, nil)
	if len(s.Projects()) != 0 {
		t.Fatalf("%d projects before any was added", len(s.Projects()))
	}
	if available, templates := s.Repositories(); len(available) != 1 || available[0].Name != "intranet" || len(templates) != 1 || templates[0].Name != "starter" {
		t.Fatalf("repositories: %v, templates: %v", available, templates)
	}
	// A template comes with what it says about itself, asked for once.
	if _, templates := s.Repositories(); templates[0].Readme != "# Start here\n" || !slices.Equal(forge.read, []string{"starter"}) {
		t.Fatalf("readme = %q, asked for %v; want it read once", templates[0].Readme, forge.read)
	}

	// When only templates made for Sprintless may be used, the others are
	// neither offered nor taken.
	s.SetSprintlessTemplatesOnly(true)
	if _, templates := s.Repositories(); len(templates) != 0 {
		t.Fatalf("templates offered: %v, want none: starter is not made for Sprintless", templates)
	}
	if _, err := s.AddProject("portal", "starter"); !errors.Is(err, ErrInvalid) || len(forge.created) != 0 {
		t.Fatalf("a project from a template not made for Sprintless: %v, created %v", err, forge.created)
	}
	s.SetSprintlessTemplatesOnly(false)

	v, err := s.AddProject("intranet", "")
	if err != nil || len(v.Missing) != 4 {
		t.Fatalf("add intranet: %v, missing %v", err, v.Missing)
	}
	// The front page gets what a project says about itself, also asked for once.
	for range 2 {
		if got := s.Readmes([]string{"intranet"}); got["intranet"] != "# Start here\n" {
			t.Fatalf("readmes = %v", got)
		}
	}
	if !slices.Equal(forge.read, []string{"starter", "intranet"}) {
		t.Fatalf("asked for %v; want each README read once", forge.read)
	}
	s.AddMachine("anna", "laptop")
	if _, err := s.Start("intranet", Change{Name: "First", Owner: "anna", Machine: "laptop"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a change in a project that is not ready: %v", err)
	}
	if available, _ := s.Repositories(); len(available) != 0 {
		t.Errorf("intranet can still be added: %v", available)
	}

	forge.heads = map[string]string{"starter": "t1"}
	v, err = s.AddProject("customer-portal", "starter")
	if err != nil || len(v.Missing) != 0 || len(forge.created) != 1 {
		t.Fatalf("new from a template: %v, missing %v, created %v", err, v.Missing, forge.created)
	}
	if _, err := s.Start("customer-portal", Change{Name: "First", Owner: "anna", Machine: "laptop"}); err != nil {
		t.Errorf("a change in the new project: %v", err)
	}

	// The project remembers the template as it was. When the template moves
	// on, the project says so, and a change brings over what it can take.
	forge.heads = map[string]string{"starter": "t2", "customer-portal": "m1"}
	s.TemplateHeads(map[string]string{"starter": "t2"})
	if p := s.Projects(); !p[1].TemplateUpdated || p[1].Template != "starter" || p[0].TemplateUpdated {
		t.Fatalf("after the template moved on: %+v", p)
	}
	file := func(sha string) File { return File{SHA: sha, Mode: "100644"} }
	forge.trees = map[string]map[string]File{
		"starter@t1":         {"Makefile": file("a"), "README.md": file("b"), "old.txt": file("c"), "kept.txt": file("d"), "mine.txt": file("e")},
		"starter@t2":         {"Makefile": file("a2"), "README.md": file("b2"), "new.txt": file("n"), "kept.txt": file("d"), "mine.txt": file("e2"), "both.txt": file("g")},
		"customer-portal@m1": {"Makefile": file("a"), "README.md": file("changed here"), "old.txt": file("c"), "kept.txt": file("d"), "mine.txt": file("e2"), "both.txt": file("g"), "app.ts": file("x")},
	}
	u, err := s.TemplateUpdate("customer-portal")
	want := []TemplateFile{{"Makefile", "changed", "take"}, {"README.md", "changed", "yours"}, {"both.txt", "added", "same"}, {"mine.txt", "changed", "same"}, {"new.txt", "added", "take"}, {"old.txt", "removed", "take"}}
	if err != nil || !slices.Equal(u.Files, want) {
		t.Fatalf("update = %+v, %v\nwant %+v", u.Files, err, want)
	}
	v, err = s.TakeTemplateUpdate("customer-portal", "anna")
	if err != nil || v.TemplateUpdated || len(v.Items) != 2 || v.Items[1].Ref != "template-update-t2" || !strings.Contains(v.Items[1].About, "README.md") {
		t.Fatalf("taking it: %+v, %v", v, err)
	}
	if forge.branch != "customer-portal template-update-t2 from m1" || len(forge.changes) != 3 || string(forge.changes[0].Data) != "what a2 holds" || forge.changes[0].Had != "a" || !forge.changes[2].Remove {
		t.Fatalf("committed %s: %+v", forge.branch, forge.changes)
	}

	for name, c := range map[string]struct {
		name, template string
		want           error
	}{
		"twice":             {"intranet", "", ErrInvalid},
		"unknown":           {"nope", "", ErrNotFound},
		"a template":        {"starter", "", ErrNotFound},
		"taken":             {"intranet", "starter", ErrInvalid},
		"badly named":       {"Customer Portal", "starter", ErrInvalid},
		"unknown template":  {"another", "nope", ErrNotFound},
		"not from template": {"another", "intranet", ErrNotFound},
	} {
		if _, err := s.AddProject(c.name, c.template); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// The next time GitHub is asked, the projects stay and nothing else becomes one.
	s.Apply([]string{"anna"}, []Repository{{Name: "intranet"}, {Name: "customer-portal"}, {Name: "other"}}, nil)
	if len(s.Projects()) != 2 {
		t.Errorf("%d projects after asking GitHub again, want 2", len(s.Projects()))
	}
	// A repository that is gone takes its project with it.
	s.Apply([]string{"anna"}, []Repository{{Name: "intranet"}}, nil)
	if len(s.Projects()) != 1 {
		t.Errorf("%d projects after one repository was deleted, want 1", len(s.Projects()))
	}
}

// An environment deployed from a branch is added behind a gate of its own.
// A merged change waits there for its approval, and the branch moves to the
// commit the change was merged as when it is given.
func TestBranchEnvironment(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna", "jonas", "sara"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
	everyone := []string{"anna", "jonas", "sara", "mikkel"}
	s.Apply(everyone, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	s.SignIn("anna") // the first to sign in is the administrator
	if _, err := s.SetRoles("jonas", []string{RoleDevOps}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMachine("anna", "laptop"); err != nil {
		t.Fatal(err)
	}

	for what, e := range map[string]Environment{
		"no name":             {Kind: EnvBranch, Branch: "release"},
		"an unknown kind":     {Kind: "cluster", Name: "Production", Branch: "release"},
		"a branch with space": {Kind: EnvBranch, Name: "Production", Branch: "my release"},
		"an unknown approver": {Kind: EnvBranch, Name: "Production", Branch: "release", Approvals: []Approval{{User: "nobody"}}},
		"an approver without access to the project": {Kind: EnvBranch, Name: "Production", Branch: "release", Approvals: []Approval{{User: "mikkel"}}},
		"an unknown role":     {Kind: EnvBranch, Name: "Production", Branch: "release", Approvals: []Approval{{Role: "king"}}},
		"a role and a person": {Kind: EnvBranch, Name: "Production", Branch: "release", Approvals: []Approval{{Role: RoleOwner, User: "sara"}}},
	} {
		if _, err := s.AddEnvironment("webshop", e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", what, err)
		}
	}
	if len(forge.branches) != 0 {
		t.Fatalf("refused, yet GitHub was asked for %v", forge.branches)
	}

	v, err := s.AddEnvironment("webshop", Environment{
		Kind: EnvBranch, Name: "Production", Branch: "release", URL: "webshop.example",
		Approvals: []Approval{{Name: "Go-live", User: "sara"}, {Role: RoleDevOps}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(forge.branches, []string{"webshop release"}) {
		t.Errorf("branches made: %v", forge.branches)
	}
	gate, action, env := v.Steps[len(v.Steps)-3], v.Steps[len(v.Steps)-2], v.Steps[len(v.Steps)-1]
	if gate.Kind != StepGate || gate.ID != "to-production" || len(gate.Requirements) != 2 || gate.Requirements[0].User != "sara" || gate.Requirements[1].Role != RoleDevOps {
		t.Fatalf("gate = %+v", gate)
	}
	if action.Kind != StepAction || action.To != "production" || action.Branch != "release" || action.RunsOn != RunnerGitHub {
		t.Errorf("action = %+v", action)
	}
	if env.Kind != StepEnvironment || env.Branch != "release" || env.Version != "0ld0ld0" || env.URL != "webshop.example" {
		t.Errorf("environment = %+v", env)
	}
	if _, err := s.AddEnvironment("webshop", Environment{Kind: EnvBranch, Name: "production", Branch: "live"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("the same name twice: err = %v", err)
	}
	if _, err := s.AddEnvironment("webshop", Environment{Kind: EnvBranch, Name: "Live", Branch: "release"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("the same branch twice: err = %v", err)
	}

	// A change is merged and then waits for its approvals.
	if v, err = s.Start("webshop", Change{Name: "Wishlist", Owner: "anna", Machine: "laptop"}); err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if v, err = s.OpenPullRequest("webshop", id, false); err != nil {
		t.Fatal(err)
	}
	got := item(t, v, id)
	if got.Gate != "to-production" || got.Kind != "release" || got.Ref != "c0ffee0" || got.State != StateWaiting || len(forge.moved) != 0 {
		t.Fatalf("after the merge: %+v (%s), moved %v", got.Item, got.State, forge.moved)
	}
	if got.Checks[0].User != "sara" || got.Checks[1].Role != RoleDevOps {
		t.Errorf("checks = %+v, want them to say who approves", got.Checks)
	}
	// GitHub telling that the pull request is merged does not finish it.
	snap.Merged, snap.Commits = []string{"#7"}, map[string]string{"#7": "c0ffee0700000000"}
	s.Apply(everyone, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if p := s.Projects()[0]; len(p.Items) != 1 {
		t.Fatalf("items after GitHub was read: %+v", p.Items)
	}

	// Each approval is given by the one it names, or someone with its role.
	if _, err := s.Approve("webshop", id, gate.Requirements[0].ID, "jonas"); !errors.Is(err, ErrForbidden) {
		t.Errorf("jonas giving sara's approval: err = %v", err)
	}
	if _, err := s.Approve("webshop", id, gate.Requirements[0].ID, "anna"); !errors.Is(err, ErrForbidden) {
		t.Errorf("an administrator giving sara's approval: err = %v", err)
	}
	if _, err := s.Approve("webshop", id, gate.Requirements[1].ID, "sara"); !errors.Is(err, ErrForbidden) {
		t.Errorf("sara approving as DevOps: err = %v", err)
	}
	if _, err := s.Approve("webshop", id, gate.Requirements[0].ID, "sara"); err != nil {
		t.Fatal(err)
	}
	// GitHub refusing to move the branch leaves the change at the gate.
	forge.refuse = errors.New("the branch has commits of its own")
	if v, err = s.Approve("webshop", id, gate.Requirements[1].ID, "jonas"); err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, id); got.Gate != "to-production" || got.Problem == "" {
		t.Errorf("refused by GitHub: %+v", got.Item)
	}
	forge.refuse = nil
	s.Apply(everyone, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if !slices.Equal(forge.moved, []string{"webshop release to c0ffee0700000000"}) {
		t.Errorf("moved %v", forge.moved)
	}
	v = s.Projects()[0]
	if len(v.Items) != 0 || envOf(t, v, "production").Version != "c0ffee0" {
		t.Errorf("after the release: items %+v, production holds %q", v.Items, envOf(t, v, "production").Version)
	}

	// What went out is written down: the change, whose it is and who
	// approved it. GitHub refusing wrote nothing down.
	log, err := s.Releases("webshop", "production")
	if err != nil || len(log) != 1 {
		t.Fatalf("the release log: %+v, %v", log, err)
	}
	if r := log[0]; r.Title != "Wishlist" || r.By != "anna" || r.Commit != "c0ffee0700000000" || r.Ref != "c0ffee0" || r.Already || r.At.IsZero() ||
		!slices.Equal(r.Approved, []Approved{{Name: "Go-live", By: "sara", Gate: "Before release to Production"}, {Name: "Approval", By: "jonas", Gate: "Before release to Production"}}) {
		t.Errorf("the release: %+v", r)
	}
	if _, err := s.Releases("webshop", "nowhere"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the log of an environment that is not there: %v", err)
	}

	// Taking the environment out keeps what its gate asked for, in no gate.
	if _, err := s.RemoveEnvironment("webshop", "local"); !errors.Is(err, ErrInvalid) {
		t.Errorf("removing Local: err = %v", err)
	}
	if v, err = s.RemoveEnvironment("webshop", "production"); err != nil {
		t.Fatal(err)
	}
	if len(v.Steps) != 7 || !slices.ContainsFunc(v.Unassigned, func(r Requirement) bool { return r.User == "sara" && r.RunsOn == "" }) {
		t.Errorf("after removing it: %d steps, not in a gate %+v", len(v.Steps), v.Unassigned)
	}
}

// A branch that is further ahead already holds the change: the change is
// through, and the environment keeps saying what it holds.
func TestBranchAlreadyAhead(t *testing.T) {
	forge := &fakeForge{ahead: true}
	s, err := OpenStore("", forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	s.AddMachine("anna", "laptop")
	if _, err := s.AddEnvironment("webshop", Environment{Kind: EnvBranch, Name: "Production", Branch: "release"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Start("webshop", Change{Name: "Wishlist", Owner: "anna", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if v, err = s.OpenPullRequest("webshop", v.Items[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if got := v.Items[0]; got.Gate != "" || len(forge.moved) != 1 || envOf(t, v, "production").Version != "0ld0ld0" {
		t.Errorf("change = %+v, moved %v, production holds %q", got.Item, forge.moved, envOf(t, v, "production").Version)
	}
	// The log says it was let through, and that it was out already.
	if log, _ := s.Releases("webshop", "production"); len(log) != 1 || !log[0].Already || log[0].Title != "Wishlist" {
		t.Errorf("the release log: %+v", log)
	}
}

// A requirement written in Sprintless is an issue on GitHub, made for
// whoever wrote it.
func TestWriteRequirementOnGitHub(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore("", forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}}})
	if o, err := s.IssueOptions("webshop"); err != nil || !slices.Equal(o.Types, []string{"Bug", "Feature"}) {
		t.Fatalf("options = %+v, %v", o, err)
	}
	v, err := s.CreateIssue("webshop", NewIssue{Title: "Track a parcel", Type: "Bug", Priority: "High", By: "anna"})
	if err != nil {
		t.Fatal(err)
	}
	if len(forge.issues) != 1 || forge.issues[0].By != "anna" {
		t.Fatalf("GitHub was asked for %+v", forge.issues)
	}
	if f := v.Epics[0].Features; v.Epics[0].ID != LooseEpic || len(f) != 1 || f[0].Ref != "#9" || f[0].Priority != "High" {
		t.Errorf("epics = %+v", v.Epics)
	}
	// An epic is an issue too. It stays an epic when GitHub is read again,
	// though GitHub lists it as an issue like any other until it has sub-issues.
	if v, err = s.CreateIssue("webshop", NewIssue{Title: "Deliveries", AsEpic: true}); err != nil {
		t.Fatal(err)
	}
	if len(v.Epics) != 2 || v.Epics[0].Ref != "#9" || v.Epics[0].Title != "Deliveries" || len(v.Epics[0].Features) != 0 || v.Epics[1].ID != LooseEpic {
		t.Fatalf("epics after one was written = %+v", v.Epics)
	}
	loose := Epic{ID: LooseEpic, Title: "Not part of an epic", Features: []Feature{{ID: "f-8", Title: "Track a parcel", Ref: "#8"}, {ID: "f-9", Title: "Deliveries", Ref: "#9"}}}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Epics: []Epic{loose}}})
	if v = s.Projects()[0]; len(v.Epics) != 2 || v.Epics[0].ID != "e-9" || len(v.Epics[1].Features) != 1 {
		t.Fatalf("epics after GitHub was read = %+v", v.Epics)
	}
	// A requirement written under it is a sub-issue of the epic's issue.
	if v, err = s.CreateIssue("webshop", NewIssue{Title: "Pick a time slot", Epic: "e-9"}); err != nil {
		t.Fatal(err)
	}
	if last := forge.issues[len(forge.issues)-1]; last.Parent != 9 || len(v.Epics[0].Features) != 1 || v.Epics[0].Features[0].Title != "Pick a time slot" {
		t.Errorf("under the epic: GitHub was asked for %+v, epics = %+v", last, v.Epics)
	}
	if _, err := s.CreateIssue("webshop", NewIssue{Title: "Nowhere", Epic: "e-404"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("under an epic that is not there: %v", err)
	}
	forge.refuse = errors.New("GitHub says: no")
	if v, err := s.CreateIssue("webshop", NewIssue{Title: "Refused"}); err == nil || len(s.Projects()[0].Epics[1].Features) != 1 {
		t.Errorf("refused by GitHub: %+v, %v", v.Epics, err)
	}
}

// The branches an environment can be deployed from are the repository's,
// without the main branch, and a new one is made from the main branch.
func TestBranchesToDeployFrom(t *testing.T) {
	forge := &fakeForge{branches: []string{"webshop staging"}}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})

	got, err := s.Branches("webshop")
	if err != nil || got.Main != "main" || !slices.Equal(got.Branches, []string{"staging"}) {
		t.Fatalf("branches = %+v, %v", got, err)
	}
	for _, name := range []string{"main", "staging", "my release", ""} {
		if _, err := s.CreateBranch("webshop", name); !errors.Is(err, ErrInvalid) {
			t.Errorf("making %q: err = %v", name, err)
		}
	}
	if got, err = s.CreateBranch("webshop", "release"); err != nil || !slices.Equal(got.Branches, []string{"release", "staging"}) {
		t.Fatalf("after making release: %+v, %v", got, err)
	}

	// One that an environment is deployed from is taken.
	if _, err := s.AddEnvironment("webshop", Environment{Kind: EnvBranch, Name: "Production", Branch: "release"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Branches("webshop"); got.Taken["release"] != "Production" {
		t.Errorf("taken = %v", got.Taken)
	}
}

// A made-up project keeps the branches made in it.
func TestDemoBranches(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.CreateBranch("webshop", "hotfix"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Branches("webshop")
	if err != nil || !slices.Contains(got.Branches, "hotfix") || slices.Contains(got.Branches, "main") {
		t.Errorf("branches = %+v, %v", got, err)
	}
}

// A project is taken out of Sprintless with its repository left as it is,
// archived, or deleted. What GitHub was asked before does not bring it back.
func TestRemoveProject(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	all := []Repository{{Name: "intranet"}, {Name: "shop"}, {Name: "old"}}
	s.Apply([]string{"anna"}, all, nil)
	for _, r := range all {
		if _, err := s.AddProject(r.Name, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveProject("intranet", "rename"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown way to remove a project: %v", err)
	}
	if err := s.RemoveProject("nothing", RemoveOnly); !errors.Is(err, ErrNotFound) {
		t.Errorf("a project that is not there: %v", err)
	}

	// Only out of Sprintless: GitHub is not asked for anything, and the
	// repository can be added again.
	if err := s.RemoveProject("intranet", RemoveOnly); err != nil {
		t.Fatal(err)
	}
	if len(forge.archived)+len(forge.removed) != 0 {
		t.Errorf("GitHub was asked to archive %v and delete %v", forge.archived, forge.removed)
	}
	if available, _ := s.Repositories(); len(s.Projects()) != 2 || len(available) != 1 || available[0].Name != "intranet" {
		t.Errorf("%d projects, and %v can be added", len(s.Projects()), available)
	}
	// GitHub was being asked about it while it was taken out.
	s.ApplyAsked([]string{"anna"}, all, []Snapshot{{ID: "intranet", Name: "intranet", Repo: "org/intranet", Members: []string{"anna"}}}, nil)
	if len(s.Projects()) != 2 {
		t.Errorf("a project that was removed came back: %d projects", len(s.Projects()))
	}
	if _, err := s.AddProject("intranet", ""); err != nil {
		t.Errorf("a project that was removed was not added again: %v", err)
	}

	// GitHub refusing leaves the project where it is.
	forge.refuse = errors.New("no")
	if err := s.RemoveProject("shop", RemoveDelete); err == nil || len(s.Projects()) != 3 {
		t.Errorf("a repository GitHub would not delete: %v, %d projects", err, len(s.Projects()))
	}
	forge.refuse = nil
	if err := s.RemoveProject("shop", RemoveDelete); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveProject("old", RemoveArchive); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(forge.removed, []string{"shop"}) || !slices.Equal(forge.archived, []string{"old"}) {
		t.Errorf("deleted %v and archived %v on GitHub", forge.removed, forge.archived)
	}
	// Neither is a repository a project can be made of any longer.
	if available, _ := s.Repositories(); len(s.Projects()) != 1 || len(available) != 0 {
		t.Errorf("%d projects, and %v can be added", len(s.Projects()), available)
	}

	// It is still gone after a restart.
	again, err := OpenStore(s.Path, forge)
	if err != nil || len(again.Projects()) != 1 || again.Projects()[0].ID != "intranet" {
		t.Errorf("after a restart: %v, %v", again.Projects(), err)
	}

	demo := NewDemoStore()
	if err := demo.RemoveProject(demo.Projects()[0].ID, RemoveOnly); !errors.Is(err, ErrInvalid) {
		t.Errorf("a made-up project was removed: %v", err)
	}
}
