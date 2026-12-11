// Package runner carries out the tests changes wait for on the Sprintless
// server and on GitHub. The server runs its own in a checkout of the change's
// branch; GitHub runs its with GitHub Actions, which the server starts and
// follows. Tests on a developer's machine are the sprintless tool's to run.
package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/model"
)

// Source is where the server fetches a change from: GitHub.
type Source interface {
	BranchHead(name, branch string) (string, error)
	// MainBranch returns the name of a repository's main branch.
	MainBranch(name string) string
	GitRemote(name string) (address string, env []string, err error)
}

// Actions is GitHub Actions, which runs the tests that run on GitHub.
type Actions interface {
	DispatchTest(name, branch, test, key string) error
	TestRun(name, branch, key string) (model.WorkflowRun, bool, error)
	RunLog(name string, id int64) (string, error)
}

// How long one test may run, and how long a run that was started on GitHub
// may take to show up before it is started again.
const (
	testTakes   = 30 * time.Minute
	showsUpIn   = 3 * time.Minute
	serverName  = "Sprintless server"
	actionsName = "GitHub Actions"
)

// Runner runs the tests changes wait for.
type Runner struct {
	Store   *model.Store
	Source  Source
	Actions Actions
	// Dir is where the server keeps a checkout of each project to test in.
	Dir string
	Log func(format string, args ...any)

	started map[string]time.Time // per run on GitHub: when it was started
}

// Run tests what waits, now and every so often, until ctx is done. The
// server's own tests and the ones on GitHub are looked after side by side, so
// a long test on the server does not keep GitHub's results waiting.
func (r *Runner) Run(ctx context.Context, every time.Duration) {
	go loop(ctx, every, r.OnServer)
	loop(ctx, every, r.OnGitHub)
}

func loop(ctx context.Context, every time.Duration, once func(context.Context)) {
	for {
		once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (r *Runner) logf(format string, args ...any) {
	if r.Log != nil {
		r.Log(format, args...)
	}
}

// report tells the store how a test went, unless it says so already.
func (r *Runner) report(j model.Job, res model.Result) {
	if j.Result.Status == res.Status && j.Result.Summary == res.Summary && j.Result.Commit == res.Commit {
		return
	}
	if _, err := r.Store.Report(j.Project, j.Item, j.Requirement, res); err != nil {
		r.logf("%s: test-%s of %q: %v", j.Project, j.Name, j.Title, err)
	}
}

// head is the commit a test is run on, or "" when it has run on it already.
func (r *Runner) head(j model.Job, machine string) string {
	head, err := j.Commit, error(nil)
	// What is merged is the commit it was merged as; a change that is not
	// is where its branch is now.
	if head == "" {
		head, err = r.Source.BranchHead(j.Project, j.Branch)
	}
	if err != nil || head == "" {
		why := fmt.Sprintf("The branch %s is not on GitHub, so there is nothing to test. The sprintless tool pushes it with the change's first commit", j.Branch)
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			why = fmt.Sprintf("Could not ask GitHub for the branch %s: %v", j.Branch, err)
		}
		r.report(j, model.Result{Status: model.StatusWaiting, Summary: why, Machine: machine})
		return ""
	}
	done := j.Result.Status == model.StatusPassed || j.Result.Status == model.StatusFailed
	if done && j.Result.Commit == head {
		return ""
	}
	return head
}

// OnServer runs the tests that wait on the Sprintless server, one at a time.
func (r *Runner) OnServer(ctx context.Context) {
	for _, j := range r.Store.Jobs(model.RunnerSprintless) {
		if ctx.Err() != nil {
			return
		}
		head := r.head(j, serverName)
		if head == "" {
			continue
		}
		r.report(j, model.Result{Status: model.StatusRunning, Summary: "Running on the Sprintless server", Commit: head, Machine: serverName})
		j.Result = model.Result{Status: model.StatusRunning, Summary: "Running on the Sprintless server", Commit: head}
		res := r.test(ctx, j, head)
		res.Machine = serverName
		r.logf("%s: test-%s of %q: %s", j.Project, j.Name, j.Title, res.Summary)
		r.report(j, res)
	}
}

// test checks the commit out in the project's folder on the server, sets it
// up and runs the test.
func (r *Runner) test(ctx context.Context, j model.Job, head string) model.Result {
	fail := func(summary string, err error) model.Result {
		return model.Result{Status: model.StatusFailed, Summary: summary, Log: err.Error(), Commit: head}
	}
	dir := filepath.Join(r.Dir, j.Project)
	address, env, err := r.Source.GitRemote(j.Project)
	if err != nil {
		return fail("Could not fetch the change", err)
	}
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
		}
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fail("Could not fetch the change", err)
		}
		if err := git("init", "--quiet"); err != nil {
			return fail("Could not fetch the change", err)
		}
	}
	// What the folder had from the test before goes, except what make setup
	// installed, which saves it doing all of that again.
	// The branch is fetched rather than the commit, which not every host
	// hands out by itself; if it has moved on since, the newer commit is tested.
	steps := [][]string{
		{"fetch", "--quiet", "--depth", "1", address, "refs/heads/" + j.Branch},
		{"checkout", "--quiet", "--force", "--detach", "FETCH_HEAD"},
	}
	if j.Commit != "" {
		// What is merged is tested as the commit it became. A host that
		// does not hand out a commit by itself gives it with the main branch.
		steps[1] = []string{"checkout", "--quiet", "--force", "--detach", j.Commit}
		if steps[0] = []string{"fetch", "--quiet", "--depth", "1", address, j.Commit}; git(steps[0]...) != nil {
			steps[0] = []string{"fetch", "--quiet", "--depth", "200", address, "refs/heads/" + r.Source.MainBranch(j.Project)}
		}
	}
	for _, args := range append(steps, []string{"clean", "-ffdxq", "-e", "node_modules"}) {
		if err := git(args...); err != nil {
			return fail("Could not fetch the change", err)
		}
	}
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil {
		head = strings.TrimSpace(string(out))
	}
	ctx, cancel := context.WithTimeout(ctx, testTakes)
	defer cancel()
	ws := agent.Workspace{Dir: dir, Machine: "Sprintless server"}
	if err := ws.Setup(ctx); err != nil {
		return fail("Could not be set up", err)
	}
	entry, _ := model.CatalogEntry(j.Catalog)
	passed, summary, log := ws.RunSuite(ctx, j.Name, entry.Command)
	status := model.StatusFailed
	if passed {
		status = model.StatusPassed
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		summary = fmt.Sprintf("Stopped after %s", testTakes)
	}
	return model.Result{Status: status, Summary: summary, Log: log, Commit: head}
}

// OnGitHub starts the tests that wait on GitHub as runs of the project's
// workflow, and reports how the runs go.
func (r *Runner) OnGitHub(ctx context.Context) {
	if r.Actions == nil {
		return
	}
	if r.started == nil {
		r.started = map[string]time.Time{}
	}
	for _, j := range r.Store.Jobs(model.RunnerGitHub) {
		if ctx.Err() != nil {
			return
		}
		head := r.head(j, actionsName)
		if head == "" {
			continue
		}
		// The run is found again by a key made of the change, the test and
		// the commit, so a restarted server does not start it twice.
		// A test that was asked to run again gets a run of its own.
		key := fmt.Sprintf("%s/%s/%s", j.Item, j.Requirement, head[:min(12, len(head))])
		if j.Result.Again > 0 {
			key += fmt.Sprintf("/again-%d", j.Result.Again)
		}
		// GitHub runs a workflow on a branch. What is merged is on the main
		// branch, and its own branch may be gone.
		if j.Commit != "" {
			j.Branch = r.Source.MainBranch(j.Project)
		}
		run, found, err := r.Actions.TestRun(j.Project, j.Branch, key)
		switch {
		case err != nil:
			r.report(j, model.Result{Status: model.StatusWaiting, Summary: "Could not ask GitHub how the run goes: " + err.Error(), Machine: actionsName})
		case !found && time.Since(r.started[key]) < showsUpIn:
			// Started a moment ago: GitHub lists a run a little after.
		case !found:
			err := r.Actions.DispatchTest(j.Project, j.Branch, j.Name, key)
			if err != nil {
				why := "Could not be started on GitHub Actions: " + err.Error()
				if errors.Is(err, model.ErrNoWorkflow) {
					why = "Not started on GitHub Actions: " + strings.TrimSuffix(err.Error(), ": "+model.ErrNoWorkflow.Error()) +
						". Projects started from the Sprintless template have it; copy it from there"
				}
				r.report(j, model.Result{Status: model.StatusWaiting, Summary: why, Machine: actionsName})
				continue
			}
			r.started[key] = time.Now()
			r.logf("%s: started test-%s of %q on GitHub Actions", j.Project, j.Name, j.Title)
			r.report(j, model.Result{Status: model.StatusRunning, Summary: "Started on GitHub Actions", Commit: head, Machine: actionsName})
		case !run.Done:
			r.report(j, model.Result{Status: model.StatusRunning, Summary: "Running on GitHub Actions", Log: "Follow it on GitHub: " + run.URL, Commit: head, Machine: actionsName})
		default:
			delete(r.started, key)
			log, err := r.Actions.RunLog(j.Project, run.ID)
			if err != nil {
				log = "What it printed could not be fetched: " + err.Error()
			}
			if len(log) > model.LogKept {
				log = "…" + strings.ToValidUTF8(log[len(log)-model.LogKept:], "")
			}
			res := model.Result{Status: model.StatusPassed, Summary: "Passed on GitHub Actions", Commit: head, Machine: actionsName, Log: "On GitHub: " + run.URL + "\n\n" + log}
			if !run.Passed {
				res.Status, res.Summary = model.StatusFailed, "Failed on GitHub Actions"
				if run.Conclusion != "" && run.Conclusion != "failure" {
					res.Summary += " (" + run.Conclusion + ")"
				}
			}
			r.logf("%s: test-%s of %q: %s", j.Project, j.Name, j.Title, res.Summary)
			r.report(j, res)
		}
	}
}
