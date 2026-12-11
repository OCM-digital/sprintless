package model

import (
	"errors"
	"slices"
	"testing"
	"time"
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
		"wishlist":    StateReady, // waits for its developer to open a pull request
		"suggestions": StateRunning,
		"pr-214":      StateBlocked, // a suite failed
		"pr-215":      StateRunning,
		"v2.8.0":      StateBlocked,
		"v2.7.3":      StateWaiting, // tests passed, approval missing
	}
	for id, state := range want {
		if got := item(t, v, id).State; got != state {
			t.Errorf("%s: state = %q, want %q", id, got, state)
		}
	}
}

func envOf(t *testing.T, v ProjectView, id string) Step {
	t.Helper()
	for _, s := range v.Steps {
		if s.Kind == StepEnvironment && s.ID == id {
			return s
		}
	}
	t.Fatalf("environment %q not found", id)
	return Step{}
}

// Taking the failed test out of the gate lets the pull request through: it
// is merged, becomes the next version, is deployed to test and waits at the
// next gate. The other pull request is still running and stays.
func TestItemPassesGateWhenItIsMet(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "e2e-smoke", "", "")
	if err != nil {
		t.Fatal(err)
	}
	got := item(t, v, "pr-214")
	if got.Gate != "to-staging" || got.Kind != "release" || got.Ref != "v2.8.1" || got.State != StateWaiting {
		t.Errorf("pr-214 = %+v, want release v2.8.1 waiting at to-staging", got.Item)
	}
	if version := envOf(t, v, "test").Version; version != "v2.8.1" {
		t.Errorf("test holds %q, want v2.8.1", version)
	}
	if other := item(t, v, "pr-215"); other.Gate != "merge" || other.Kind != "pr" {
		t.Errorf("pr-215 = %+v, want it still at merge", other.Item)
	}
}

func TestApprove(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.Approve("webshop", "v2.7.3", "load", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("approving a test: err = %v", err)
	}
	if _, err := s.Approve("webshop", "pr-214", "release-approval", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("approving at another gate: err = %v", err)
	}
	if _, err := s.Approve("webshop", "nope", "release-approval", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown item: err = %v", err)
	}
	v, err := s.Approve("webshop", "v2.7.3", "release-approval", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "v2.7.3"); got.State != StateDone || got.Gate != "" {
		t.Errorf("v2.7.3 = %+v, want it through every gate", got.Item)
	}
	if version := envOf(t, v, "prod").Version; version != "v2.7.3" {
		t.Errorf("production holds %q, want v2.7.3", version)
	}
}

func TestStartChange(t *testing.T) {
	s := NewDemoStore()
	anna := func(name string, features ...string) Change {
		return Change{Name: name, Owner: "Anna", Machine: "anna-workstation", Features: features}
	}
	c := anna("  Gift card balance!  ", "f-202", "f-212")
	c.About = " Show what is left on a card. "
	v, err := s.Start("webshop", c)
	if err != nil {
		t.Fatal(err)
	}
	got := v.Items[len(v.Items)-1]
	if got.Title != "Gift card balance!" || got.Ref != "gift-card-balance" || got.Kind != "branch" || got.Gate != "open-pr" ||
		got.Owner != "Anna" || got.About != "Show what is left on a card." {
		t.Errorf("new change = %+v", got.Item)
	}
	if len(got.Features) != 2 || got.Features[0].Status != "doing" {
		t.Errorf("features of the new change = %+v", got.Features)
	}
	// It is checked out where it was started; her other machine is untouched.
	if v.Checkouts["anna-workstation"] != got.ID || v.Checkouts["anna-thinkpad"] != "wishlist" {
		t.Errorf("checkouts = %v", v.Checkouts)
	}
	// The demo's own changes know their features too.
	if f := item(t, v, "pr-214").Features; len(f) != 1 || f[0].ID != "f-201" {
		t.Errorf("features of pr-214 = %+v", f)
	}

	someoneElses := anna("Other")
	someoneElses.Machine = "mikkel-laptop"
	for name, c := range map[string]struct {
		change Change
		want   error
	}{
		"no name":                   {anna(" !! "), ErrInvalid},
		"branch already exists":     {anna("Gift Card Balance"), ErrInvalid},
		"unknown feature":           {anna("Other", "nope"), ErrNotFound},
		"feature in another change": {anna("Other", "f-213", "f-202"), ErrInvalid},
		"feature that is done":      {anna("Other", "f-198"), ErrInvalid},
		"somebody else's machine":   {someoneElses, ErrInvalid},
	} {
		if _, err := s.Start("webshop", c.change); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A refused start took no features: f-213 is still free.
	if _, err := s.Start("webshop", anna("Wishlist reminder", "f-213")); err != nil {
		t.Errorf("f-213 was taken by a refused start: %v", err)
	}
	// A requirement that is assigned to someone else can be taken into a change.
	if _, err := s.Start("webshop", anna("Other", "f-182")); err != nil {
		t.Errorf("a feature assigned to another: %v", err)
	}
}

func TestCheckout(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Checkout("webshop", "anna-thinkpad", "suggestions", "Anna")
	if err != nil {
		t.Fatal(err)
	}
	if v.Checkouts["anna-thinkpad"] != "suggestions" {
		t.Errorf("checkouts = %v", v.Checkouts)
	}
	for name, c := range map[string]struct {
		machine, item string
		want          error
	}{
		"somebody else's machine": {"mikkel-laptop", "wishlist", ErrInvalid},
		"a pull request":          {"anna-thinkpad", "pr-214", ErrInvalid},
		"unknown change":          {"anna-thinkpad", "nope", ErrNotFound},
		"unknown machine":         {"nobodys-pc", "wishlist", ErrInvalid},
	} {
		if _, err := s.Checkout("webshop", c.machine, c.item, "Anna"); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// Somebody else's change can be worked on too, on your own machine.
	if v, err := s.Checkout("webshop", "mikkel-laptop", "wishlist", "Mikkel"); err != nil {
		t.Errorf("Mikkel working on Anna's change: %v", err)
	} else if v.Checkouts["mikkel-laptop"] != "wishlist" {
		t.Errorf("checkouts = %v", v.Checkouts)
	}
	// A change that becomes a pull request is no longer checked out anywhere.
	for _, check := range []string{"unit", "lint"} {
		if _, err := s.Move("webshop", check, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Move("webshop", "file-review", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.OpenPullRequest("webshop", "wishlist", false); err != nil {
		t.Fatal(err)
	}
	v, err = s.OpenPullRequest("webshop", "suggestions", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "suggestions"); got.Kind != "pr" || len(v.Checkouts) != 0 {
		t.Errorf("suggestions = %+v, checkouts = %v; want a pull request checked out nowhere", got.Item, v.Checkouts)
	}
}

// A change stays in local development until its developer opens a pull
// request, and that takes passing the local checks first.
func TestOpenPullRequest(t *testing.T) {
	s := NewDemoStore()
	if got := item(t, webshop(t, s), "wishlist"); got.Kind != "branch" || got.State != StateReady {
		t.Fatalf("wishlist = %+v (%s), want a branch that is ready and still local", got.Item, got.State)
	}
	if _, err := s.OpenPullRequest("webshop", "suggestions", false); !errors.Is(err, ErrInvalid) {
		t.Errorf("a change whose checks are running: err = %v, want ErrInvalid", err)
	}
	v, err := s.OpenPullRequest("webshop", "wishlist", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "wishlist"); got.Kind != "pr" || got.Ref != "#216" || got.Gate != "merge" || got.Unsynced != "" || got.Draft {
		t.Errorf("wishlist = %+v, want pull request #216 at merge, pushed", got.Item)
	}
	if _, err := s.OpenPullRequest("webshop", "wishlist", false); !errors.Is(err, ErrInvalid) {
		t.Errorf("opening it twice: err = %v, want ErrInvalid", err)
	}
	if _, err := s.OpenPullRequest("webshop", "nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown change: err = %v, want ErrNotFound", err)
	}
}

// A draft is tested like any pull request, but no gate lets it through until
// it is marked ready.
func TestDraftIsNotMerged(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.OpenPullRequest("webshop", "wishlist", true); err != nil {
		t.Fatal(err)
	}
	var v ProjectView
	var err error
	for _, check := range []string{"integration", "e2e-smoke", "pr-review"} {
		if v, err = s.Report("webshop", "wishlist", check, Result{Status: StatusPassed}); err != nil {
			t.Fatal(err)
		}
	}
	// A draft has no pull request number yet: it is only known to Sprintless.
	if got := item(t, v, "wishlist"); got.Kind != "pr" || got.Ref != "wishlist-page" || got.Gate != "merge" || got.State != StateWaiting || !got.Draft {
		t.Fatalf("wishlist = %+v (%s), want a draft waiting at merge", got.Item, got.State)
	}
	if _, err := s.Ready("webshop", "pr-215"); !errors.Is(err, ErrInvalid) {
		t.Errorf("marking a pull request that is no draft: err = %v, want ErrInvalid", err)
	}
	if v, err = s.Ready("webshop", "wishlist"); err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "wishlist"); got.Kind != "release" || got.Draft {
		t.Errorf("wishlist = %+v, want it merged once it is ready", got.Item)
	}
}

// The tool on the developer's machine reports results and whether the machine
// is clean. Passing the local checks does not open a pull request by itself.
func TestReportAndSync(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Report("webshop", "suggestions", "unit", Result{Status: StatusPassed, Summary: "Passed in 2 s"})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []string{"lint", "file-review"} {
		if v, err = s.Report("webshop", "suggestions", check, Result{Status: StatusPassed}); err != nil {
			t.Fatal(err)
		}
	}
	if got := item(t, v, "suggestions"); got.Kind != "branch" || got.State != StateReady {
		t.Errorf("suggestions = %+v (%s), want it ready and still a branch", got.Item, got.State)
	}
	// Every finished run is kept and can be read afterwards, the newest
	// first, with what it printed only when one is opened.
	s.Report("webshop", "suggestions", "unit", Result{Status: StatusRunning})
	s.Report("webshop", "suggestions", "unit", Result{Status: StatusFailed, Summary: "Failed after 1 s", Log: "not ok", Commit: "abc", Machine: "laptop", By: "anna"})
	runs, err := s.Runs("webshop", "unit")
	if err != nil || len(runs) != 2 || runs[0].Status != StatusFailed || runs[0].Log != "" || runs[0].Change == "" || runs[0].Machine != "laptop" || runs[1].Summary != "Passed in 2 s" {
		t.Fatalf("runs = %+v, %v; want the failed one, then the one that passed", runs, err)
	}
	if run, err := s.Run("webshop", runs[0].ID); err != nil || run.Log != "not ok" {
		t.Fatalf("run = %+v, %v; want what it printed", run, err)
	}
	if _, err := s.Run("webshop", 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a run that is not there: %v", err)
	}
	for range RunsKept + 5 {
		s.Report("webshop", "suggestions", "unit", Result{Status: StatusPassed})
	}
	if runs, _ := s.Runs("webshop", "unit"); len(runs) != RunsKept {
		t.Fatalf("%d runs kept, want %d", len(runs), RunsKept)
	}
	// A test of local development can be asked for again: it waits once more.
	if v, err = s.Rerun("webshop", "suggestions", "unit", "anna"); err != nil {
		t.Fatal(err)
	}
	if c := item(t, v, "suggestions").Checks[0]; c.RequirementID != "unit" || c.Status != StatusWaiting {
		t.Errorf("unit after it was asked for again = %+v, want it waiting", c)
	}
	if _, err := s.Rerun("webshop", "suggestions", "file-review", "anna"); !errors.Is(err, ErrInvalid) {
		t.Errorf("running a review again: err = %v, want ErrInvalid", err)
	}
	// The request has a number, which stays while the test runs again.
	again := item(t, v, "suggestions").Results["unit"].Again
	if v, _ = s.Report("webshop", "suggestions", "unit", Result{Status: StatusRunning}); again == 0 || item(t, v, "suggestions").Results["unit"].Again != again {
		t.Errorf("asked again as number %d, and while it runs: %+v", again, item(t, v, "suggestions").Results["unit"])
	}
	if _, err := s.Rerun("webshop", "v2.7.3", "unit", "anna"); !errors.Is(err, ErrInvalid) {
		t.Errorf("running a test again that the change does not wait for: err = %v, want ErrInvalid", err)
	}
	if _, err := s.Report("webshop", "suggestions", "e2e-full", Result{Status: StatusPassed}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a check its gate does not ask for: err = %v, want ErrInvalid", err)
	}
	if _, err := s.Report("webshop", "suggestions", "unit", Result{Status: "fine"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown status: err = %v, want ErrInvalid", err)
	}
	if v, err = s.Sync("webshop", "suggestions", " 1 file changed "); err != nil || item(t, v, "suggestions").Unsynced != "1 file changed" {
		t.Errorf("sync: %v, %+v", err, item(t, v, "suggestions").Item)
	}
	if _, err := s.Sync("webshop", "pr-215", "1 file changed"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a pull request has no machine to be clean on: err = %v, want ErrInvalid", err)
	}
}

func TestAddMachine(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.AddMachine("Anna", "anna-new"); err != nil || !s.owns("Anna", "anna-new") {
		t.Errorf("add: %v", err)
	}
	if _, err := s.AddMachine("Jonas", "anna-new"); !errors.Is(err, ErrInvalid) {
		t.Errorf("somebody else's machine: err = %v, want ErrInvalid", err)
	}
	if _, err := s.AddMachine("Nobody", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown person: err = %v, want ErrNotFound", err)
	}
}

func TestRunners(t *testing.T) {
	s := NewDemoStore()

	// The checks done while developing only run on the developer's machine.
	for _, runner := range []string{RunnerSprintless, RunnerGitHub} {
		if _, err := s.Move("webshop", "lint", "open-pr", runner); !errors.Is(err, ErrInvalid) {
			t.Errorf("local check on %q: err = %v", runner, err)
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

	// An AI review runs where an agent can, which is not on GitHub.
	if _, err := s.Move("webshop", "pr-review", "merge", RunnerGitHub); !errors.Is(err, ErrInvalid) {
		t.Errorf("review on github: err = %v", err)
	}
	if v, err = s.Move("webshop", "pr-review", "open-pr", RunnerDeveloper); err != nil {
		t.Fatal(err)
	}
	if got := req(t, v, "open-pr", "pr-review").RunsOn; got != RunnerDeveloper {
		t.Errorf("review runs on %q", got)
	}

	// An approval is given in Sprintless only: not on GitHub, and never on
	// the developer's machine.
	if _, err := s.Move("webshop", "release-approval", "open-pr", RunnerDeveloper); !errors.Is(err, ErrInvalid) {
		t.Errorf("approval on the developer's machine: err = %v", err)
	}
	if _, err := s.Move("webshop", "release-approval", "to-prod", RunnerGitHub); !errors.Is(err, ErrInvalid) {
		t.Errorf("approval on GitHub: err = %v", err)
	}
	if v, err = s.Move("webshop", "release-approval", "to-prod", RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	if got := req(t, v, "to-prod", "release-approval").RunsOn; got != RunnerSprintless {
		t.Errorf("approval is on %q", got)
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

// A test added on a change exists only on that change's branch until it is
// merged. After that it can be put in a gate, and is then no longer new.
func TestNewSuiteWaitsForItsChange(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.Move("webshop", "search", "to-staging", RunnerSprintless); !errors.Is(err, ErrInvalid) {
		t.Errorf("unmerged suite into a gate: err = %v", err)
	}
	// Empty the gate before merge, so the pull request that adds it is merged.
	for _, id := range []string{"integration", "e2e-smoke", "pr-review"} {
		if _, err := s.Move("webshop", id, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.Move("webshop", "search", "to-staging", RunnerSprintless)
	if err != nil {
		t.Fatal(err)
	}
	if got := req(t, v, "to-staging", "search"); got.AddedBy != "" || got.RunsOn != RunnerSprintless {
		t.Errorf("search in to-staging = %+v", got)
	}
	// The other new suite belongs to a change that is still local.
	if _, err := s.Move("webshop", "wishlist", "to-staging", RunnerSprintless); !errors.Is(err, ErrInvalid) {
		t.Errorf("suite of a local change into a gate: err = %v", err)
	}
}

func TestMoveOutOfPipeline(t *testing.T) {
	s := NewDemoStore()
	v, err := s.Move("webshop", "load", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v.Unassigned); n != 5 || v.Unassigned[4].ID != "load" || v.Unassigned[4].RunsOn != "" {
		t.Errorf("unassigned = %+v, want load added", v.Unassigned)
	}
	// An approval is kept too, until it is deleted.
	v, err = s.Move("webshop", "release-approval", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Unassigned) != 6 || len(gateOf(t, v, "to-prod").Requirements) != 0 {
		t.Errorf("approval was not taken out: %+v", v)
	}
	// With nothing left to ask for, the gate lets the release through.
	if got := item(t, v, "v2.7.3").State; got != StateDone {
		t.Errorf("state after the gate was emptied = %q, want %q", got, StateDone)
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

func TestAddAndDelete(t *testing.T) {
	s := NewDemoStore()
	before := len(webshop(t, s).Unassigned)

	v, err := s.Add("webshop", Requirement{Kind: KindSuite, Name: " checkout ", Duration: "5 min", Detail: " The checkout flow "})
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Unassigned[before]; got.ID != "checkout" || got.Name != "checkout" || got.Detail != "The checkout flow" || got.Duration != "5 min" {
		t.Errorf("new test = %+v", got)
	}
	v, err = s.Add("webshop", Requirement{Kind: KindApproval, Name: "Security sign-off", Detail: "Anna"})
	if err != nil {
		t.Fatal(err)
	}
	approval := v.Unassigned[before+1]
	if approval.ID == "" || approval.Detail != "Anna" {
		t.Errorf("new approval = %+v", approval)
	}

	// What was added can be put in a gate like anything else.
	if v, err = s.Move("webshop", "checkout", "merge", RunnerGitHub); err != nil {
		t.Fatal(err)
	}
	if got := item(t, v, "pr-215").State; got != StateRunning {
		t.Errorf("pr-215 state = %q", got)
	}
	if v, err = s.Move("webshop", approval.ID, "merge", RunnerSprintless); err != nil {
		t.Fatal(err)
	}
	if n := len(gateOf(t, v, "merge").Requirements); n != 5 {
		t.Errorf("merge has %d requirements, want 5", n)
	}

	for name, r := range map[string]Requirement{
		"test name that is no make target": {Kind: KindSuite, Name: "Check Out"},
		"test that already exists":         {Kind: KindSuite, Name: "unit"},
		"review without a name":            {Kind: KindReview, Name: "  "},
		"unknown kind":                     {Kind: "wish", Name: "x"},
	} {
		if _, err := s.Add("webshop", r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}

	if v, err = s.Delete("webshop", "checkout"); err != nil {
		t.Fatal(err)
	}
	if n := len(gateOf(t, v, "merge").Requirements); n != 4 {
		t.Errorf("merge has %d requirements after delete, want 4", n)
	}
	if _, err := s.Delete("webshop", "checkout"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: err = %v", err)
	}
}

// Anyone can write a requirement. In a made-up project it gets the next
// number and is shown among the ones that are not part of an epic.
func TestWriteRequirement(t *testing.T) {
	s := NewDemoStore()
	o, err := s.IssueOptions("webshop")
	if err != nil || len(o.Assignees) == 0 || len(o.Labels) == 0 || len(o.Types) == 0 || len(o.Priorities) == 0 {
		t.Fatalf("options = %+v, %v", o, err)
	}
	if _, err := s.CreateIssue("webshop", NewIssue{Title: "  "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no title: err = %v", err)
	}
	v, err := s.CreateIssue("webshop", NewIssue{Title: " Track a parcel ", Assignees: []string{"Anna", "Jonas"}, Labels: []string{"bug", "own"}, Type: "Feature", Priority: "High"})
	if err != nil {
		t.Fatal(err)
	}
	last := v.Epics[len(v.Epics)-1]
	if last.ID != LooseEpic || len(last.Features) != 1 {
		t.Fatalf("epics end with %+v", last)
	}
	f := last.Features[0]
	if f.Title != "Track a parcel" || f.Ref != "#216" || f.Status != "todo" || f.Assignee != "Anna" || !f.AssignedTo("Jonas") ||
		len(f.Labels) != 2 || f.Labels[0].Color == "" || f.Type != "Feature" || f.Priority != "High" {
		t.Errorf("issue = %+v", f)
	}
	if v, _ = s.CreateIssue("webshop", NewIssue{Title: "Another"}); len(v.Epics[len(v.Epics)-1].Features) != 2 {
		t.Errorf("the second one did not land beside the first")
	}
}

// A machine is online once its tool has been heard from, and only that one.
func TestOnline(t *testing.T) {
	s := NewDemoStore()
	s.Demo = false
	if on := s.People()[0].Online; len(on) != 0 {
		t.Fatalf("online before any machine was heard from: %v", on)
	}
	people, err := s.AddMachine("Anna", "anna-workstation")
	if err != nil || !slices.Equal(people[0].Online, []string{"anna-workstation"}) {
		t.Fatalf("online after anna-workstation was heard from: %v, %v", people[0].Online, err)
	}
	s.heard["anna-workstation"] = time.Now().Add(-2 * onlineFor)
	if on := s.People()[0].Online; len(on) != 0 {
		t.Fatalf("still online long after it was last heard from: %v", on)
	}
}

// A requirement can be changed, and keeps the change that carries it. It can
// be put before or after another, across epics, and stays there.
func TestChangeAndOrderRequirements(t *testing.T) {
	s := NewDemoStore()
	if _, err := s.UpdateIssue("webshop", "f-201", IssueEdit{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no title: err = %v", err)
	}
	if _, err := s.UpdateIssue("webshop", "f-0", IssueEdit{NewIssue: NewIssue{Title: "x"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: err = %v", err)
	}
	v, err := s.UpdateIssue("webshop", "f-201", IssueEdit{NewIssue: NewIssue{Title: "Pay by gift card", Body: "At checkout.", Assignees: []string{"Anna"}, Priority: "High"}})
	if err != nil {
		t.Fatal(err)
	}
	find := func(v ProjectView, id string) (Feature, []string) {
		var found Feature
		var beside []string
		for _, e := range v.Epics {
			if i := slices.IndexFunc(e.Features, func(f Feature) bool { return f.ID == id }); i >= 0 {
				found = e.Features[i]
				for _, f := range e.Features {
					beside = append(beside, f.ID)
				}
			}
		}
		return found, beside
	}
	if f, _ := find(v, "f-201"); f.Title != "Pay by gift card" || f.Body != "At checkout." || f.Ref != "#201" || f.ItemID != "pr-214" || f.Status != "doing" || f.Priority != "High" || f.Assignee != "Anna" {
		t.Errorf("changed to %+v", f)
	}
	if v, _ = s.UpdateIssue("webshop", "f-202", IssueEdit{NewIssue: NewIssue{Title: "Balance"}, Done: true}); v.ID == "" {
		t.Fatal("closing it failed")
	} else if f, _ := find(v, "f-202"); f.Status != "done" {
		t.Errorf("closed, but %+v", f)
	}

	// Last in its epic to first, then after a requirement of another epic.
	if v, err = s.MoveIssue("webshop", "f-203", "f-198", ""); err != nil {
		t.Fatal(err)
	}
	if _, beside := find(v, "f-203"); !slices.Equal(beside, []string{"f-203", "f-198", "f-201", "f-202"}) {
		t.Errorf("the epic lists %v", beside)
	}
	if v, err = s.MoveIssue("webshop", "f-203", "", "f-212"); err != nil {
		t.Fatal(err)
	}
	moved, beside := find(v, "f-203")
	after, _ := find(v, "f-212")
	next, _ := find(v, "f-213")
	if !slices.Equal(beside, []string{"f-198", "f-201", "f-202", "f-203"}) || moved.Rank != after.Rank+1 || next.Rank != moved.Rank+1 {
		t.Errorf("the epic lists %v, and the ranks are %d, %d, %d", beside, after.Rank, moved.Rank, next.Rank)
	}
	// One written afterwards goes last.
	v, _ = s.CreateIssue("webshop", NewIssue{Title: "New"})
	if f := v.Epics[len(v.Epics)-1].Features[0]; f.Rank <= next.Rank {
		t.Errorf("the new one has rank %d", f.Rank)
	}
	if _, err := s.MoveIssue("webshop", "f-203", "f-203", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("before itself: err = %v", err)
	}
	if _, err := s.MoveIssue("webshop", "f-203", "f-0", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("before an unknown one: err = %v", err)
	}
}

// A person approves last: the approval goes after the gate's tests, and it
// cannot be given before they have passed.
func TestApprovalsComeLast(t *testing.T) {
	s := NewDemoStore()
	v := webshop(t, s)
	var gate Step
	for _, st := range v.Steps {
		if st.Kind == StepGate && slices.ContainsFunc(st.Requirements, func(r Requirement) bool { return r.ID == "release-approval" }) {
			gate = st
		}
	}
	// A test put in the gate after the approval is still before it.
	if _, err := s.Add("webshop", Requirement{Kind: KindSuite, Name: "smoke-late"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Move("webshop", "smoke-late", gate.ID, RunnerSprintless)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range v.Steps {
		if st.ID == gate.ID {
			if last := st.Requirements[len(st.Requirements)-1]; last.Kind != KindApproval {
				t.Errorf("last in %s is %q, want the approval", st.Name, last.Name)
			}
		}
	}
	got := item(t, v, "v2.7.3")
	if c := got.Checks[len(got.Checks)-1]; c.Kind != KindApproval || !c.Later {
		t.Errorf("last check = %+v, want the approval, waiting for the tests", c)
	}
	if _, err := s.Approve("webshop", "v2.7.3", "release-approval", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("approving before smoke-late passed: err = %v", err)
	}
	if _, err := s.Report("webshop", "v2.7.3", "smoke-late", Result{Status: StatusPassed}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve("webshop", "v2.7.3", "release-approval", ""); err != nil {
		t.Errorf("approving once the tests passed: %v", err)
	}
}
