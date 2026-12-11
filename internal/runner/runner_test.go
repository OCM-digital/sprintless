package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

// forge is GitHub as far as a change needs it to get to the gate after
// local development. What else it is asked panics.
type forge struct{ model.Forge }

func (forge) EnsureBranch(name, branch string) (string, error) { return "m1", nil }
func (forge) Merge(repo string, number int) (string, error)    { return "c1", nil }
func (forge) Ahead(repo, branch string) (int, bool, error)     { return 1, true, nil }
func (forge) OpenPullRequest(repo, branch, title, body string) (int, error) {
	return 7, nil
}

// repo is a git repository on disk that stands in for the one on GitHub.
type repo struct{ dir string }

func (r repo) BranchHead(name, branch string) (string, error) {
	out, err := exec.Command("git", "-C", r.dir, "rev-parse", "refs/heads/"+branch).Output()
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(string(out)), nil
}

func (r repo) MainBranch(name string) string { return "main" }

func (r repo) GitRemote(name string) (string, []string, error) { return r.dir, nil, nil }

// store has a project whose gate before merge runs e2e on runner, and a
// change waiting there.
func store(t *testing.T, runner string) (*model.Store, string) {
	t.Helper()
	s, err := model.OpenStore(filepath.Join(t.TempDir(), "state.json"), forge{})
	if err != nil {
		t.Fatal(err)
	}
	snap := model.Snapshot{ID: "shop", Name: "Shop", Repo: "org/shop", Members: []string{"anna"}, Suites: []string{"e2e"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []model.Repository{{Name: "shop"}}, []model.Snapshot{snap})
	if _, err := s.AddMachine("anna", "laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move("shop", "e2e", "merge", runner); err != nil {
		t.Fatal(err)
	}
	v, err := s.Start("shop", model.Change{Name: "Wishlist", Owner: "anna", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.Items[0].ID
	if _, err := s.OpenPullRequest("shop", id, false); err != nil {
		t.Fatal(err)
	}
	return s, id
}

func check(t *testing.T, s *model.Store, id string) model.Check {
	t.Helper()
	for _, it := range s.Projects()[0].Items {
		if it.ID == id {
			return it.Checks[0]
		}
	}
	t.Fatalf("no change %s", id)
	return model.Check{}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
}

func TestOnServer(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not here")
	}
	s, id := store(t, model.RunnerSprintless)
	origin := t.TempDir()
	git(t, origin, "init", "--quiet", "--initial-branch", "wishlist")
	write := func(makefile string) {
		if err := os.WriteFile(filepath.Join(origin, "Makefile"), []byte(makefile), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, origin, "add", "Makefile")
		git(t, origin, "commit", "--quiet", "-m", "change")
	}
	write("test-e2e:\n\t@echo the page shows\n\t@false\n")
	r := &Runner{Store: s, Source: repo{origin}, Dir: t.TempDir()}

	r.OnServer(context.Background())
	c := check(t, s, id)
	if c.Status != model.StatusFailed || !strings.HasPrefix(c.Summary, "Failed after") || !strings.Contains(c.Log, "the page shows") {
		t.Fatalf("a failing test: %+v", c)
	}
	// Nothing new on the branch, so it is not run again.
	r.OnServer(context.Background())
	if again := check(t, s, id); again.Summary != c.Summary {
		t.Errorf("run again on the same commit: %+v", again)
	}
	// A new commit is tested again.
	write("test-e2e:\n\t@echo all good\n")
	r.OnServer(context.Background())
	// Passed, it is let through the gate and merged.
	if items := s.Projects()[0].Items; len(items) != 1 || items[0].Commit != "c1" {
		t.Fatalf("after a fix: %+v", items)
	}
}

// What is merged is tested as the commit it was merged as, whatever the
// main branch has got since.
func TestMergedIsTestedAsItsCommit(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not here")
	}
	origin := t.TempDir()
	git(t, origin, "init", "--quiet", "--initial-branch", "main")
	commit := func(says string) string {
		if err := os.WriteFile(filepath.Join(origin, "Makefile"), []byte("test-e2e:\n\t@echo "+says+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, origin, "add", "Makefile")
		git(t, origin, "commit", "--quiet", "-m", says)
		head, _ := repo{origin}.BranchHead("shop", "main")
		return head
	}
	merged := commit("merged")
	commit("later")
	r := &Runner{Source: repo{origin}, Dir: t.TempDir()}
	job := model.Job{Project: "shop", Name: "e2e", Commit: merged}
	if head := r.head(job, serverName); head != merged {
		t.Fatalf("what is tested: %s, want %s", head, merged)
	}
	res := r.test(context.Background(), job, merged)
	if res.Status != model.StatusPassed || res.Commit != merged || !strings.Contains(res.Log, "merged") || strings.Contains(res.Log, "later") {
		t.Errorf("the test of what was merged: %+v", res)
	}
	// Run already on that commit, it is not run again.
	job.Result = res
	if head := r.head(job, serverName); head != "" {
		t.Errorf("run again: %s", head)
	}
}

// actions is GitHub Actions: it lists the runs it was asked to start.
type actions struct {
	refuse  error
	started []string
	runs    map[string]model.WorkflowRun
}

func (a *actions) DispatchTest(name, branch, test, key string) error {
	if a.refuse != nil {
		return a.refuse
	}
	a.started = append(a.started, fmt.Sprintf("%s %s test-%s %s", name, branch, test, key))
	return nil
}

func (a *actions) TestRun(name, branch, key string) (model.WorkflowRun, bool, error) {
	run, ok := a.runs[key]
	return run, ok, nil
}

func (a *actions) RunLog(name string, id int64) (string, error) {
	return "expected the page to show", nil
}

func TestOnGitHub(t *testing.T) {
	s, id := store(t, model.RunnerGitHub)
	origin := t.TempDir()
	git(t, origin, "init", "--quiet", "--initial-branch", "wishlist")
	git(t, origin, "commit", "--quiet", "--allow-empty", "-m", "change")
	head, _ := repo{origin}.BranchHead("shop", "wishlist")
	key := id + "/e2e/" + head[:12]

	// Without the workflow, it waits and says what is missing.
	gh := &actions{refuse: fmt.Errorf("the repository has no .github/workflows/sprintless.yml: %w", model.ErrNoWorkflow)}
	r := &Runner{Store: s, Source: repo{origin}, Actions: gh}
	r.OnGitHub(context.Background())
	if c := check(t, s, id); c.Status != model.StatusWaiting || !strings.Contains(c.Summary, "sprintless.yml") || strings.Contains(c.Summary, "no workflow") {
		t.Fatalf("without a workflow: %+v", c)
	}

	// Started once, however often it is looked at before GitHub lists it.
	gh.refuse = nil
	r.OnGitHub(context.Background())
	r.OnGitHub(context.Background())
	if len(gh.started) != 1 || gh.started[0] != "shop wishlist test-e2e "+key {
		t.Fatalf("started %q", gh.started)
	}
	if c := check(t, s, id); c.Status != model.StatusRunning {
		t.Errorf("once started: %+v", c)
	}

	gh.runs = map[string]model.WorkflowRun{key: {ID: 1, URL: "https://github.com/run/1"}}
	r.OnGitHub(context.Background())
	if c := check(t, s, id); c.Status != model.StatusRunning || c.Summary != "Running on GitHub Actions" {
		t.Errorf("while it runs: %+v", c)
	}
	gh.runs[key] = model.WorkflowRun{ID: 1, Done: true, Conclusion: "failure", URL: "https://github.com/run/1"}
	r.OnGitHub(context.Background())
	c := check(t, s, id)
	if c.Status != model.StatusFailed || c.Summary != "Failed on GitHub Actions" || !strings.Contains(c.Log, "expected the page to show") || !strings.Contains(c.Log, "https://github.com/run/1") {
		t.Fatalf("once it failed: %+v", c)
	}
	// Done on this commit, it is not started again.
	r.OnGitHub(context.Background())
	if len(gh.started) != 1 {
		t.Errorf("started again: %q", gh.started)
	}
	// Asked to run again, it gets a new run on the same commit, and that
	// run is the one that counts.
	if _, err := s.Rerun("shop", id, c.RequirementID, "anna"); err != nil {
		t.Fatal(err)
	}
	r.OnGitHub(context.Background())
	r.OnGitHub(context.Background())
	if len(gh.started) != 2 || !strings.HasPrefix(gh.started[1], gh.started[0]+"/again-") {
		t.Fatalf("after it was asked to run again: %q", gh.started)
	}
	if c := check(t, s, id); c.Status != model.StatusRunning {
		t.Errorf("while it runs again: %+v", c)
	}
}
