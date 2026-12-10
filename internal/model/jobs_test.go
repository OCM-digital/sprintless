package model

import (
	"errors"
	"path/filepath"
	"testing"
)

// A test in a gate after local development waits on its runner for a change
// that is submitted, and a submitted change can be moved back to be worked on.
func TestJobsAndMoveBack(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"unit", "e2e"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if _, err := s.AddMachine("anna", "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move("webshop", "unit", "open-pr", RunnerDeveloper); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move("webshop", "e2e", "merge", RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	if p := s.Projects()[0]; p.Steps[2].Name != "Submit pull request" {
		t.Errorf("the action is called %q", p.Steps[2].Name)
	}
	v, err := s.Start("webshop", Change{Name: "Wishlist page", Owner: "anna", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if _, err := s.MoveBack("webshop", id); !errors.Is(err, ErrInvalid) {
		t.Errorf("a change in development was moved back: %v", err)
	}
	if jobs := s.Jobs(RunnerSprintless); len(jobs) != 0 {
		t.Errorf("a change in development waits on the server: %+v", jobs)
	}
	if _, err := s.Report("webshop", id, "unit", Result{Status: StatusPassed}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenPullRequest("webshop", id, false); err != nil {
		t.Fatal(err)
	}
	jobs := s.Jobs(RunnerSprintless)
	if len(jobs) != 1 || jobs[0].Name != "e2e" || jobs[0].Branch != "wishlist-page" || jobs[0].Item != id {
		t.Fatalf("jobs on the server: %+v", jobs)
	}
	if other := s.Jobs(RunnerGitHub); len(other) != 0 {
		t.Errorf("jobs on GitHub: %+v", other)
	}
	if _, err := s.Report("webshop", id, "e2e", Result{Status: StatusFailed, Summary: "Failed after 3s", Commit: "abc"}); err != nil {
		t.Fatal(err)
	}
	if got := item(t, s.Projects()[0], id); got.State != StateBlocked {
		t.Errorf("after a failed test: %s", got.State)
	}

	// Back in development, its pull request is closed and the checks start over.
	v, err = s.MoveBack("webshop", id)
	if err != nil {
		t.Fatal(err)
	}
	got := item(t, v, id)
	if got.Kind != "branch" || got.Ref != "wishlist-page" || got.Gate != "open-pr" || len(got.Results) != 0 || got.State != StateWaiting {
		t.Errorf("moved back: %+v (%s)", got.Item, got.State)
	}
	if len(forge.closed) != 1 || forge.closed[0] != 7 {
		t.Errorf("closed %v, want pull request 7", forge.closed)
	}
	if jobs := s.Jobs(RunnerSprintless); len(jobs) != 0 {
		t.Errorf("a change moved back still waits on the server: %+v", jobs)
	}

	// Submitted again, it gets a new pull request.
	if _, err := s.Report("webshop", id, "unit", Result{Status: StatusPassed}); err != nil {
		t.Fatal(err)
	}
	if v, err = s.OpenPullRequest("webshop", id, false); err != nil || item(t, v, id).Ref != "#8" {
		t.Errorf("submitted again: %v %+v", err, v.Items)
	}
}

// A change in development is deleted with its branch, and what it covered
// can be taken up again.
func TestDeleteChange(t *testing.T) {
	forge := &fakeForge{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "webshop", Name: "Webshop", Repo: "org/webshop", Members: []string{"anna", "bo"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"},
		Epics: []Epic{{ID: "e-1", Title: "Wishlist", Ref: "#1", Features: []Feature{{ID: "f-2", Title: "Wishlist page", Ref: "#2", Status: "todo"}}}}}
	s.Apply([]string{"anna", "bo"}, []Repository{{Name: "webshop"}}, []Snapshot{snap})
	if _, err := s.AddMachine("anna", "laptop"); err != nil {
		t.Fatal(err)
	}
	v, err := s.Start("webshop", Change{Name: "Wishlist page", Owner: "anna", Machine: "laptop", Features: []string{"f-2"}})
	if err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if _, err := s.DeleteChange("webshop", id, "bo"); !errors.Is(err, ErrForbidden) {
		t.Errorf("someone else deleted the change: %v", err)
	}
	if v, err = s.DeleteChange("webshop", id, "anna"); err != nil {
		t.Fatal(err)
	}
	if len(v.Items) != 0 || len(v.Checkouts) != 0 || len(forge.deleted) != 1 || forge.deleted[0] != "webshop wishlist-page" {
		t.Errorf("after deleting: items %+v, checkouts %v, deleted %v", v.Items, v.Checkouts, forge.deleted)
	}
	if f := v.Epics[0].Features[0]; f.ItemID != "" || f.Status != "todo" {
		t.Errorf("the requirement it covered: %+v", f)
	}
	if _, err := s.DeleteChange("webshop", id, "anna"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}
