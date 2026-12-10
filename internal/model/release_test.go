package model

import (
	"errors"
	"strings"
	"testing"
)

// A new project asks, while developing, that it works from zero; taken out
// of the gate, the check is not put back.
func TestFromZeroByDefault(t *testing.T) {
	FromZeroForAll = true
	defer func() { FromZeroForAll = false }()
	p := newProject("webshop")
	local := p.gate("open-pr")
	if len(local.Requirements) != 1 || local.Requirements[0].Catalog != CatalogFromZero || local.Requirements[0].RunsOn != RunnerDeveloper {
		t.Fatalf("a new project's checks while developing: %+v", local.Requirements)
	}
	local.Requirements = nil
	p.withFromZero()
	if len(p.gate("open-pr").Requirements) != 0 {
		t.Errorf("it was put back: %+v", p.gate("open-pr").Requirements)
	}
	// A project from before gets it once.
	old := newPipeline("old")
	old.withFromZero()
	if got := old.gate("open-pr").Requirements; len(got) != 1 || got[0].ID != "from-zero" {
		t.Errorf("a project from before: %+v", got)
	}
}

func TestReleaseMain(t *testing.T) {
	forge := &fakeForge{heads: map[string]string{"webshop": "abc1234def"}}
	s := &Store{Forge: forge}
	s.Apply([]string{"anna"}, []Repository{{Name: "webshop"}}, []Snapshot{{ID: "webshop", Name: "webshop", Repo: "org/webshop", Members: []string{"anna"}, Suites: []string{"smoke"}, Commands: []string{"setup", "up", "package"}}})

	// With nowhere to release to, there is nothing to do.
	if _, err := s.ReleaseMain("webshop", "anna"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "no environment behind the merge") {
		t.Fatalf("without an environment: %v", err)
	}
	v, err := s.AddEnvironment("webshop", Environment{Kind: EnvBranch, Name: "Production", Branch: "production", By: "anna"})
	if err != nil {
		t.Fatal(err)
	}
	gate := ""
	for _, st := range v.Steps {
		if st.Kind == StepGate && !st.Local && st.ID != "merge" {
			gate = st.ID
		}
	}
	if gate == "" {
		t.Fatalf("the environment has no gate: %+v", v.Steps)
	}
	// With an approval in front of the environment, main waits for it.
	if v, err = s.Add("webshop", Requirement{Kind: KindApproval, Name: "Go", User: "anna"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Move("webshop", v.Unassigned[len(v.Unassigned)-1].ID, gate, RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Move("webshop", "smoke", gate, RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	forge.moved = nil
	v, err = s.ReleaseMain("webshop", "anna")
	if err != nil {
		t.Fatal(err)
	}
	it := v.Items[len(v.Items)-1]
	if it.Kind != "release" || it.Ref != "abc1234" || it.Gate != gate || len(forge.moved) != 0 {
		t.Fatalf("main on its way: %+v, moved %v", it.Item, forge.moved)
	}
	// The same commit is not sent twice while it is on its way.
	if _, err := s.ReleaseMain("webshop", "anna"); !errors.Is(err, ErrInvalid) {
		t.Errorf("sent twice: %v", err)
	}
	// The test of the gate is run for it, on the commit it is.
	jobs := s.Jobs(RunnerSprintless)
	if len(jobs) != 1 || jobs[0].Item != it.ID || jobs[0].Commit != "abc1234def" || jobs[0].Name != "smoke" {
		t.Fatalf("what the server is to test: %+v", jobs)
	}
	if _, err = s.Report("webshop", it.ID, "smoke", Result{Status: StatusPassed, Commit: "abc1234def"}); err != nil {
		t.Fatal(err)
	}
	// Approved, it is released: the environment's branch is moved to it.
	approval := it.Checks[len(it.Checks)-1].RequirementID
	if v, err = s.Approve("webshop", it.ID, approval, "anna"); err != nil {
		t.Fatal(err)
	}
	if len(forge.moved) != 1 || !strings.Contains(forge.moved[0], "production") || !strings.Contains(forge.moved[0], "abc1234def") {
		t.Errorf("moved: %v", forge.moved)
	}
}
