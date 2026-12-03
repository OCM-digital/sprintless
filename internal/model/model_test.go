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

func webshop(t *testing.T, s *Store) ProjectView {
	t.Helper()
	return s.Projects()[0]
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
	if got := item(t, v, "pr-214").GateID; got != "merge" {
		t.Errorf("pr-214 gate = %q, want merge", got)
	}
}

func TestMovingFailedSuiteOutOfGateUnblocks(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "e2e-smoke", "to-staging", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "pr-214").State; got != StateReady {
		t.Errorf("pr-214 state after move = %q, want %q", got, StateReady)
	}
	if got := v.Gates[2].Requirements[0].ID; got != "e2e-smoke" {
		t.Errorf("first requirement of to-staging = %q, want e2e-smoke", got)
	}
}

func TestMoveWithinGateReorders(t *testing.T) {
	s := NewDemoStore()
	// The index counts positions after the moved requirement is taken out.
	v, err := s.Move("webshop", "unit", "open-pr", 99)
	if err != nil {
		t.Fatal(err)
	}
	reqs := v.Gates[0].Requirements
	if len(reqs) != 3 || reqs[2].ID != "unit" {
		t.Errorf("requirements = %+v, want unit last of 3", reqs)
	}
}

func TestMoveOutOfPipeline(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "load", "", -1)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v.Unassigned); n != 3 || v.Unassigned[2].ID != "load" {
		t.Errorf("unassigned = %+v, want load added", v.Unassigned)
	}
	// An approval has nowhere to live outside a gate, so it is removed.
	v, err = s.Move("webshop", "release-approval", "", -1)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Unassigned) != 3 || len(v.Gates[3].Requirements) != 0 {
		t.Errorf("approval was not removed: %+v", v)
	}
	if got := item(t, v, "v2.7.3").State; got != StateReady {
		t.Errorf("empty gate state = %q, want %q", got, StateReady)
	}
}

func TestMoveErrorsLeaveStateAlone(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.Move("webshop", "unit", "nope", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown gate: err = %v", err)
	}
	if _, err := s.Move("webshop", "nope", "merge", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown requirement: err = %v", err)
	}
	if got := webshop(t, s).Gates[0].Requirements[0].ID; got != "unit" {
		t.Errorf("unit moved despite error, first is %q", got)
	}
}

func TestSetRunsOnAndAdd(t *testing.T) {
	s := NewDemoStore()
	v, err := s.SetRunsOn("webshop", "e2e-full", RunsOnGitHub)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Gates[2].Requirements[0].RunsOn; got != RunsOnGitHub {
		t.Errorf("runsOn = %q", got)
	}
	if _, err := s.SetRunsOn("webshop", "e2e-full", "moon"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad location: err = %v", err)
	}
	if _, err := s.SetRunsOn("webshop", "release-approval", RunsOnLocal); !errors.Is(err, ErrInvalid) {
		t.Errorf("approval runs on: err = %v", err)
	}

	v, err = s.Add("webshop", "merge", KindApproval)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v.Gates[1].Requirements); n != 4 {
		t.Errorf("merge has %d requirements, want 4", n)
	}
	// A new approval nobody has given yet holds the pull request back.
	if got := item(t, v, "pr-215").State; got != StateRunning {
		t.Errorf("pr-215 state = %q", got)
	}
	if _, err := s.Add("webshop", "merge", "suite"); !errors.Is(err, ErrInvalid) {
		t.Errorf("add suite: err = %v", err)
	}
}
