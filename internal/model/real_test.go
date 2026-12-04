package model

import (
	"errors"
	"path/filepath"
	"testing"
)

type fakeForge struct {
	opened []string
	merged []int
	refuse error
}

func (f *fakeForge) OpenPullRequest(repo, branch, title, body string) (int, error) {
	if f.refuse != nil {
		return 0, f.refuse
	}
	f.opened = append(f.opened, repo+" "+branch+" "+title+" | "+body)
	return 6 + len(f.opened), nil
}

func (f *fakeForge) Merge(repo string, number int) error {
	if f.refuse != nil {
		return f.refuse
	}
	f.merged = append(f.merged, number)
	return nil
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
		ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"unit", "e2e"},
		Epics: []Epic{{ID: "e-1", Title: "Wishlist", Ref: "#1", Features: []Feature{
			{ID: "f-2", Title: "Wishlist page", Ref: "#2", Status: "todo", Assignee: "anna"},
		}}},
	}
	s.Apply([]string{"anna"}, []Snapshot{snap})
	s.Apply([]string{"anna"}, []Snapshot{snap}) // asking twice adds nothing twice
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
	s.Apply([]string{"anna"}, []Snapshot{snap})
	if got := item(t, s.Projects()[0], id); got.State != StateReady || got.Features[0].Status != "doing" || !s.owns("anna", "laptop") {
		t.Fatalf("after a restart: %+v (%s), features %+v", got.Item, got.State, got.Features)
	}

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
	s.Apply([]string{"anna"}, []Snapshot{snap})
	if p := s.Projects()[0]; len(p.Items) != 0 || p.Epics[0].Features[0].Status != "done" {
		t.Errorf("after the merge: items %+v, task %+v", p.Items, p.Epics[0].Features[0])
	}
}
