package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

// What happens to the developer's changes elsewhere is said once, after the
// first look, which only takes note.
func TestNotice(t *testing.T) {
	var said []string
	a := &Agent{Config: Config{User: "anna"}, Log: func(line string) { said = append(said, line) }}
	p := model.ProjectView{ID: "shop", Name: "Shop", Steps: []model.Step{
		{ID: "open-pr", Kind: model.StepGate, Name: "While developing", Local: true},
		{ID: "merge", Kind: model.StepGate, Name: "Before merge"},
	}}
	change := model.ItemView{Item: model.Item{ID: "c1", Kind: "branch", Title: "Wishlist", Ref: "wishlist", Branch: "wishlist", Owner: "anna", Gate: "open-pr"}}
	someone := model.ItemView{Item: model.Item{ID: "c2", Kind: "branch", Title: "Not mine", Owner: "bo", Gate: "open-pr"}}
	p.Items = []model.ItemView{change, someone}
	a.notice(p)
	if len(said) != 0 {
		t.Fatalf("the first look said %q", said)
	}

	change.Kind, change.Ref, change.Gate = "pr", "#7", "merge"
	change.Checks = []model.Check{{RequirementID: "e2e", Kind: model.KindSuite, Name: "e2e", RunsOn: "sprintless", Status: model.StatusWaiting}}
	p.Items = []model.ItemView{change}
	a.notice(p)
	change.Checks[0].Status, change.Checks[0].Summary = model.StatusFailed, "Failed after 3s"
	p.Items = []model.ItemView{change}
	a.notice(p)
	a.notice(p)
	p.Items = nil
	a.notice(p)
	want := []string{
		`Shop: "Wishlist" was submitted as a pull request #7`,
		`Shop: test-e2e of "Wishlist" failed (Failed after 3s)`,
		`Shop: "Wishlist" is gone`,
	}
	if strings.Join(said, "\n") != strings.Join(want, "\n") {
		t.Errorf("said:\n%s\nwant:\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
}

func TestActivity(t *testing.T) {
	a := &Activity{Path: filepath.Join(t.TempDir(), "activity.log")}
	if got := a.Last(5); len(got) != 0 {
		t.Fatalf("before anything: %+v", got)
	}
	a.Add("one")
	a.Add("  two\nlines ")
	got := a.Last(5)
	if len(got) != 2 || got[0].Text != "one" || got[1].Text != "two lines" {
		t.Fatalf("got %+v", got)
	}
	if got := a.Last(1); len(got) != 1 || got[0].Text != "two lines" {
		t.Errorf("the last one: %+v", got)
	}
	// It does not grow without end.
	for range 6000 {
		a.Add(strings.Repeat("x", 60))
	}
	if all := a.Last(100000); len(all) > 4500 || all[len(all)-1].Text != strings.Repeat("x", 60) {
		t.Errorf("after many: %d lines", len(all))
	}
}
