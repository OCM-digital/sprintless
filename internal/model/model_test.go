package model

import (
	"errors"
	"testing"
)

func item(t *testing.T, v ProjectView, id string) ItemView {
	t.Helper()
	for _, it := range v.Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("item %q not found", id)
	return ItemView{}
}

func gateOf(t *testing.T, v ProjectView, id string) Step {
	t.Helper()
	for _, s := range v.Steps {
		if s.Kind == StepGate && s.ID == id {
			return s
		}
	}
	t.Fatalf("gate %q not found", id)
	return Step{}
}

func req(t *testing.T, v ProjectView, gateID, id string) Requirement {
	t.Helper()
	for _, r := range gateOf(t, v, gateID).Requirements {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("requirement %q not in gate %q", id, gateID)
	return Requirement{}
}

func webshop(t *testing.T, s *Store) ProjectView {
	t.Helper()
	return s.Projects()[0]
}

func TestDemoFeaturesPointAtRealItems(t *testing.T) {
	for _, p := range NewDemoStore().Projects() {
		if len(p.Epics) == 0 {
			t.Errorf("%s has no epics", p.ID)
		}
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.ItemID != "" {
					item(t, p, f.ItemID)
				}
			}
		}
	}
}

func TestEvaluateStates(t *testing.T) {
	v := webshop(t, NewDemoStore())
	want := map[string]string{
		"wishlist": StateRunning, // an agent is still reviewing
		"pr-214":   StateBlocked, // a suite failed
		"pr-215":   StateRunning,
		"v2.8.0":   StateBlocked,
		"v2.7.3":   StateWaiting, // tests passed, approval missing
	}
	for id, state := range want {
		if got := item(t, v, id).State; got != state {
			t.Errorf("%s: state = %q, want %q", id, got, state)
		}
	}
}

func TestMovingFailedSuiteOutOfGateUnblocks(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "e2e-smoke", "to-staging", RunnerGitHub)
	if err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "pr-214").State; got != StateReady {
		t.Errorf("pr-214 state after move = %q, want %q", got, StateReady)
	}
	if reqs := gateOf(t, v, "to-staging").Requirements; reqs[len(reqs)-1].ID != "e2e-smoke" {
		t.Errorf("to-staging = %+v, want e2e-smoke last", reqs)
	}
}

func TestRunners(t *testing.T) {
	s := NewDemoStore()

	// Any runner can be used while the developer is present.
	for _, runner := range []string{RunnerDeveloper, RunnerSprintless, RunnerGitHub} {
		v, err := s.Move("webshop", "unit", "open-pr", runner)
		if err != nil {
			t.Fatal(err)
		}
		if got := req(t, v, "open-pr", "unit").RunsOn; got != runner {
			t.Errorf("unit runs on %q, want %q", got, runner)
		}
	}

	// Later gates take every runner but the developer's machine.
	v, err := s.Move("webshop", "unit", "to-staging", RunnerGitHub)
	if err != nil {
		t.Fatal(err)
	}
	if got := req(t, v, "to-staging", "unit").RunsOn; got != RunnerGitHub {
		t.Errorf("unit runs on %q, want github", got)
	}
	for _, runner := range []string{RunnerDeveloper, "moon", ""} {
		if _, err := s.Move("webshop", "unit", "merge", runner); !errors.Is(err, ErrInvalid) {
			t.Errorf("unit to merge on %q: err = %v", runner, err)
		}
	}
	// The refused moves left the suite where it was.
	if got := req(t, webshop(t, s), "to-staging", "unit").RunsOn; got != RunnerGitHub {
		t.Errorf("unit runs on %q after refused moves", got)
	}

	// Approvals and reviews do not run anywhere.
	v, err = s.Move("webshop", "release-approval", "merge", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := req(t, v, "merge", "release-approval").RunsOn; got != "" {
		t.Errorf("approval runs on %q", got)
	}
}

func TestPlaceAction(t *testing.T) {
	s := NewDemoStore()
	action := func(v ProjectView, id string) Step {
		for _, st := range v.Steps {
			if st.Kind == StepAction && st.ID == id {
				return st
			}
		}
		t.Fatalf("action %q not found", id)
		return Step{}
	}

	v, err := s.Place("webshop", "deploy-prod", RunnerGitHub)
	if err != nil {
		t.Fatal(err)
	}
	if got := action(v, "deploy-prod"); got.RunsOn != RunnerGitHub || got.To != "prod" {
		t.Errorf("deploy-prod = %+v, want it on github delivering to prod", got)
	}
	// Nobody deploys from a laptop, and a merge happens on GitHub.
	for name, c := range map[string]struct {
		action, runner string
		want           error
	}{
		"deploy from the developer's machine": {"deploy-prod", RunnerDeveloper, ErrInvalid},
		"unknown runner":                      {"deploy-prod", "moon", ErrInvalid},
		"fixed action":                        {"do-merge", RunnerSprintless, ErrInvalid},
		"a gate is not an action":             {"merge", RunnerGitHub, ErrNotFound},
	} {
		if _, err := s.Place("webshop", c.action, c.runner); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got := action(webshop(t, s), "deploy-prod").RunsOn; got != RunnerGitHub {
		t.Errorf("deploy-prod runs on %q after refused moves", got)
	}
}

func TestMoveOutOfPipeline(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "load", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v.Unassigned); n != 3 || v.Unassigned[2].ID != "load" || v.Unassigned[2].RunsOn != "" {
		t.Errorf("unassigned = %+v, want load added", v.Unassigned)
	}
	// An approval has nowhere to live outside a gate, so it is removed.
	v, err = s.Move("webshop", "release-approval", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Unassigned) != 3 || len(gateOf(t, v, "to-prod").Requirements) != 0 {
		t.Errorf("approval was not removed: %+v", v)
	}
	if got := item(t, v, "v2.7.3").State; got != StateReady {
		t.Errorf("empty gate state = %q, want %q", got, StateReady)
	}
}

func TestMoveErrorsLeaveStateAlone(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.Move("webshop", "unit", "nope", RunnerSprintless); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown gate: err = %v", err)
	}
	// An action is not a gate, so nothing can be dropped on it.
	if _, err := s.Move("webshop", "unit", "do-merge", RunnerSprintless); !errors.Is(err, ErrNotFound) {
		t.Errorf("action as gate: err = %v", err)
	}
	if _, err := s.Move("webshop", "nope", "merge", RunnerSprintless); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown requirement: err = %v", err)
	}
	if got := gateOf(t, webshop(t, s), "open-pr").Requirements[0].ID; got != "unit" {
		t.Errorf("unit moved despite error, first is %q", got)
	}
}

func TestAdd(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Add("webshop", "merge", KindApproval)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(gateOf(t, v, "merge").Requirements); n != 4 {
		t.Errorf("merge has %d requirements, want 4", n)
	}
	if got := item(t, v, "pr-215").State; got != StateRunning {
		t.Errorf("pr-215 state = %q", got)
	}
	if _, err := s.Add("webshop", "merge", "suite"); !errors.Is(err, ErrInvalid) {
		t.Errorf("add suite: err = %v", err)
	}
}
