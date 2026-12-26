package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Agent keeps this machine and the server in step with each other.
type Agent struct {
	Config Config
	Client *Client
	Log    func(string) // told what the agent does, one line at a time
	// Reload, when set, reads the configuration again before every look, so
	// a folder picked in the terminal is the one the agent works in.
	Reload func() (Config, error)
	// Tools has the agent install what Sprintless needs on the machine and
	// is not there, before it starts on the projects.
	Tools bool

	known bool              // whether the server has been told about this machine
	demo  *bool             // whether the server's projects are made up, once known
	git   string            // what comes before owner/name.git to fetch a repository
	seen  map[string]string // per project: the change the server last had this machine on
	ran   map[string]string // per change: the commit its checks were last run on
	env   map[string]string // per project: the secrets its .env file was last written from
	wrote map[string]bool   // per project: whether this tool's .env file should be there
	// Per project: its local server, make up, when it was started here.
	servers map[string]*devServer
	// Per project and change: what the agent saw of it the last time.
	glimpses map[string]map[string]glimpse
	// Per project: what make setup was last tried for since this started,
	// so one that fails is not run over and over.
	setUp map[string]string
	// Whether installing mise has been tried since this started.
	triedMise bool
	// What the line the server asks things over answers from.
	link linked
}

func (a *Agent) say(format string, args ...any) {
	if a.Log != nil {
		a.Log(fmt.Sprintf(format, args...))
	}
}

// Workspace returns the folder a project has on this machine.
func (a *Agent) Workspace(projectID string) Workspace {
	return Workspace{Dir: a.Config.Folder(projectID), Machine: a.Config.Machine}
}

// Run looks at the server and the folders every other second until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	// Checks can take minutes, so the machine says it is there on its own.
	go func(user, machine string) {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				a.Client.AddMachine(user, machine)
			}
		}
	}(a.Config.User, a.Config.Machine)
	if a.Tools {
		EnsureTools(ctx, a.say)
	}
	// Sprintless Coder reaches this machine over a line of its own.
	go a.Link(ctx)
	failing := false
	for {
		// A server that was started again may have forgotten this machine.
		if !a.known {
			a.known = a.Client.AddMachine(a.Config.User, a.Config.Machine) == nil
		}
		if err := a.look(ctx); err != nil {
			if !failing {
				a.say("%v", err)
			}
			failing, a.known = true, false
		} else {
			failing = false
		}
		select {
		case <-ctx.Done():
			a.stopDevServers()
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// look is one Tick, with the folders held still so that nobody moves one
// while it is worked in.
func (a *Agent) look(ctx context.Context) error {
	unlock, _ := lockFolders(-1)
	defer unlock()
	if a.Reload != nil {
		if cfg, err := a.Reload(); err == nil {
			a.Config = cfg
		}
	}
	return a.Tick(ctx)
}

// Tick brings every project the developer has access to up to date once.
func (a *Agent) Tick(ctx context.Context) error {
	projects, err := a.Client.Projects()
	if err != nil {
		return err
	}
	a.note(projects)
	var first error
	for _, p := range projects {
		if !slices.Contains(p.Members, a.Config.User) {
			continue
		}
		// An expansion machine is made for one project, and leaves the rest
		// of the developer's projects to their other machines.
		if only := Expansion(); only != "" && p.ID != only {
			continue
		}
		a.notice(p)
		if err := a.project(ctx, p); err != nil && first == nil {
			first = fmt.Errorf("%s: %w", p.Name, err)
		}
	}
	return first
}

// Local returns the developer's changes that are still in local development.
func Local(p model.ProjectView, user string) []model.ItemView {
	var out []model.ItemView
	for _, it := range p.Items {
		if it.Owner == user && it.Kind == "branch" {
			out = append(out, it)
		}
	}
	return out
}

func find(items []model.ItemView, match func(model.ItemView) bool) *model.ItemView {
	if i := slices.IndexFunc(items, match); i >= 0 {
		return &items[i]
	}
	return nil
}

func (a *Agent) project(ctx context.Context, p model.ProjectView) error {
	if a.seen == nil {
		a.seen, a.ran = map[string]string{}, map[string]string{}
	}
	ws := a.Workspace(p.ID)
	a.devServer(p, ws)
	mine := Local(p, a.Config.User)
	wantID := p.Checkouts[a.Config.Machine]
	// Someone else's change, picked to work on here as well.
	if find(mine, func(it model.ItemView) bool { return it.ID == wantID }) == nil {
		if it := find(p.Items, func(it model.ItemView) bool { return it.ID == wantID && it.Kind == "branch" }); it != nil {
			mine = append(mine, *it)
		}
	}
	want := find(mine, func(it model.ItemView) bool { return it.ID == wantID })
	// A project gets its folder when the first change is worked on here.
	if !ws.Exists() {
		if want == nil {
			return nil
		}
		if err := a.makeFolder(ctx, p, ws); err != nil {
			return err
		}
	}
	a.secrets(p, ws)
	branch, err := ws.Branch()
	if err != nil {
		return err
	}
	onBranch := find(mine, func(it model.ItemView) bool { return it.Ref == branch })
	seen, known := a.seen[p.ID]
	a.seen[p.ID] = wantID

	switch {
	case want != nil && want.Ref == branch:
		// The server and the folder agree.
	case want != nil && (wantID != seen || !known) && !(onBranch != nil && !known):
		// The developer picked another change, on the website or in the terminal.
		err := ws.Switch(want.Ref)
		if errors.Is(err, ErrNotClean) && onBranch != nil {
			a.say("%s: commit your work before switching to %q. Staying on %q.", p.Name, want.Title, onBranch.Title)
			if _, err := a.Client.Checkout(p.ID, a.Config.Machine, onBranch.ID); err != nil {
				return err
			}
			a.seen[p.ID] = onBranch.ID
			break
		}
		if err != nil {
			return fmt.Errorf("could not switch to %q: %w", want.Title, err)
		}
		a.say("%s: switched to %q on the branch %s", p.Name, want.Title, want.Ref)
		onBranch = want
	case want == nil && wantID == "" && onBranch != nil && (!known || seen != ""):
		// The developer put the change down on the website, now or while this
		// was not running: the folder goes back to the main branch, so it is
		// on none of their changes.
		err := ws.Switch("main")
		if errors.Is(err, ErrNotClean) {
			a.say("%s: commit your work before putting %q down. Staying on it.", p.Name, onBranch.Title)
			if _, err := a.Client.Checkout(p.ID, a.Config.Machine, onBranch.ID); err != nil {
				return err
			}
			a.seen[p.ID] = onBranch.ID
			break
		}
		if err != nil {
			return fmt.Errorf("could not put %q down: %w", onBranch.Title, err)
		}
		a.say("%s: put %q down; the folder is on main", p.Name, onBranch.Title)
		onBranch = nil
	case onBranch != nil:
		// The developer switched branch by hand; tell the server.
		if _, err := a.Client.Checkout(p.ID, a.Config.Machine, onBranch.ID); err != nil {
			return err
		}
		a.seen[p.ID] = onBranch.ID
	}
	// The folder is set up for what is in it now: when it never was, as when
	// a tool was missing the first time, and again when the change that is
	// worked on asks for other tools or packages than the folder has. Without
	// it neither the website nor a test starts.
	if print := ws.setupPrint(); !ws.IsSetUp() && a.setUp[p.ID] != print {
		a.say("%s: installing what the project needs, with make setup in %s", p.Name, ws.Dir)
		a.setup(ctx, p, ws)
	}
	if onBranch == nil {
		return nil
	}

	// Every commit goes to GitHub as it is made, on the change's own branch.
	// So "not clean" only ever means work that is not committed.
	if ws.Unpushed() > 0 {
		if err := ws.Push(branch); err != nil {
			return err
		}
		a.say("%s: pushed %s to GitHub", p.Name, branch)
	}
	if unsynced := ws.Unsynced(); unsynced != onBranch.Unsynced {
		if _, err := a.Client.Sync(p.ID, onBranch.ID, unsynced); err != nil {
			return err
		}
	}
	return a.check(ctx, p, ws, *onBranch)
}

// setup runs make setup in a project's folder, once for what is in it. A
// machine without mise, which every project runs its tools through, gets it
// first.
func (a *Agent) setup(ctx context.Context, p model.ProjectView, ws Workspace) {
	if a.setUp == nil {
		a.setUp = map[string]string{}
	}
	a.setUp[p.ID] = ws.setupPrint()
	err := ws.Setup(ctx)
	if errors.Is(err, ErrNoMise) && !a.triedMise {
		a.triedMise = true
		a.say("mise is not installed on this machine, and every project runs its tools through it. Installing it from https://mise.run")
		installing, cancel := context.WithTimeout(ctx, 5*time.Minute)
		failed := InstallMise(installing)
		cancel()
		if failed != nil {
			a.say("mise could not be installed: %v. Install it yourself (curl https://mise.run | sh, or brew install mise) and start sprintless again", failed)
			return
		}
		a.say("mise is installed")
		err = ws.Setup(ctx)
	}
	if err != nil {
		a.say("%s: %v", p.Name, err)
		return
	}
	a.say("%s: set up", p.Name)
}

// secrets writes the project's .env file from the secrets of the environment
// that is local development, when they have changed and the developer may
// see them. A .env file the developer wrote is left alone.
func (a *Agent) secrets(p model.ProjectView, ws Workspace) {
	local := slices.IndexFunc(p.Steps, func(s model.Step) bool { return s.Kind == model.StepEnvironment })
	if local < 0 {
		return
	}
	id := p.Steps[local].ID
	// Asked again when the secrets change, and when who may see them does.
	now := fmt.Sprintf("%d %v", p.SecretVersions[id], p.SecretAccess[id])
	if a.env == nil {
		a.env, a.wrote = map[string]string{}, map[string]bool{}
	}
	// Asked again too when the file it wrote has been deleted.
	if last, asked := a.env[p.ID]; asked && last == now && (!a.wrote[p.ID] || ws.HasEnv()) {
		return
	}
	if p.SecretVersions[id] == 0 {
		a.env[p.ID] = now
		return
	}
	text, allowed, err := a.Client.Env(p.ID, id)
	if err != nil {
		return // tried again at the next look
	}
	deleted := a.wrote[p.ID] && !ws.HasEnv()
	a.env[p.ID] = now
	a.wrote[p.ID] = false
	if !allowed {
		return
	}
	switch wrote, err := ws.WriteEnv(p.Steps[local].Name, text); {
	case err != nil:
		a.say("%s: %v", p.Name, err)
	case wrote && deleted:
		a.wrote[p.ID] = true
		a.say("%s: wrote .env again from the secrets of %s", p.Name, p.Steps[local].Name)
	case wrote:
		a.wrote[p.ID] = true
		a.say("%s: wrote .env from the secrets of %s", p.Name, p.Steps[local].Name)
	}
}

func (a *Agent) makeFolder(ctx context.Context, p model.ProjectView, ws Workspace) error {
	if a.demo == nil {
		demo, git, err := a.Client.Info()
		if err != nil {
			return err
		}
		a.demo, a.git = &demo, git
	}
	if !*a.demo {
		a.say("%s: fetching %s from GitHub into %s and setting it up", p.Name, p.Repo, ws.Dir)
		if err := ws.Clone(a.git, p.Repo); err != nil {
			return err
		}
		a.setup(ctx, p, ws)
		return nil
	}
	var suites []string
	for _, s := range p.Steps {
		for _, r := range s.Requirements {
			if r.Kind == model.KindSuite {
				suites = append(suites, r.Name)
			}
		}
	}
	a.say("%s: made-up project, so %s starts as an empty repository", p.Name, ws.Dir)
	return ws.InitDemo(p.Name, suites)
}

// check runs the tests local development asks for on this machine. They run
// when a change has not been tested yet and again after every new commit.
func (a *Agent) check(ctx context.Context, p model.ProjectView, ws Workspace, it model.ItemView) error {
	developer := slices.IndexFunc(p.Runners, func(r model.Runner) bool { return r.Developer })
	if developer < 0 {
		return nil
	}
	var suites []model.Check
	untested := false
	for _, c := range it.Checks {
		if c.Kind == model.KindSuite && c.RunsOn == p.Runners[developer].ID {
			suites = append(suites, c)
			untested = untested || c.Status == model.StatusWaiting
		}
	}
	head := ws.Head()
	last, tested := a.ran[it.ID]
	a.ran[it.ID] = head
	if !untested && (!tested || last == head) {
		return nil
	}
	// With nothing new committed, only what was asked for again is run.
	again := tested && last == head
	for _, c := range suites {
		if again && c.Status != model.StatusWaiting {
			continue
		}
		if _, err := a.Client.Report(p.ID, it.ID, c.RequirementID, model.StatusRunning, "Running on "+a.Config.Machine, ""); err != nil {
			return err
		}
		runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		// A test Sprintless comes with is run the way this binary knows it,
		// not the way the server says, so the server cannot have a machine
		// run whatever it likes.
		entry, _ := model.CatalogEntry(c.Catalog)
		passed, summary, log := ws.RunSuite(runCtx, c.Name, entry.Command)
		cancel()
		status := model.StatusFailed
		if passed {
			status = model.StatusPassed
		}
		a.say("%s: test-%s on %q: %s", p.Name, c.Name, it.Title, summary)
		// What it printed goes along whether it passed or failed, so the run can be read afterwards.
		res := model.Result{Status: status, Summary: summary, Log: log, Commit: head, Machine: a.Config.Machine}
		if _, err := a.Client.ReportRun(p.ID, it.ID, c.RequirementID, res); err != nil {
			return err
		}
	}
	return nil
}
