// Package model holds the pipeline and the rule that decides whether
// something may pass a gate.
//
// A pipeline is a row of steps of three kinds:
//
//   - an environment is a place the software lives (local, test, production)
//   - an action is something that happens (open pull request, merge, deploy)
//   - a gate stands in front of an action and lists what must be true first
//
// Environments do no work. The work is done by runners: every requirement in a
// gate and every action is carried out on one of them. The checks done while
// developing only run on the developer's machine, and nothing after them does,
// because no developer is there. AI reviews only run where an agent can, and
// nobody approves their own work from their own machine.
//
// What moves through the pipeline is a change: a named piece of work that
// covers some features. It starts as a branch on a developer's machine,
// becomes a pull request and then a version, and keeps its name all the way.
// It waits at a gate until everything the gate asks for is met; then the
// actions behind the gate happen and it stops at the next gate.
package model

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/OCM-digital/sprintless/internal/vault"
)

// Step kinds.
const (
	StepEnvironment = "environment"
	StepAction      = "action"
	StepGate        = "gate"
)

// Requirement kinds.
const (
	KindSuite    = "suite"    // a `make test-<name>` target
	KindApproval = "approval" // a person must approve
	KindReview   = "review"   // an AI agent must review
)

// Check statuses and item states.
const (
	StatusPassed  = "passed"
	StatusFailed  = "failed"
	StatusRunning = "running"
	StatusWaiting = "waiting"

	StateBlocked = "blocked"
	StateRunning = "running"
	StateWaiting = "waiting"
	StateReady   = "ready"
	StateDone    = "done"
)

// Requirement is one thing a gate demands.
//
// A suite is a `make test-<name>` target. Nobody types suites into
// Sprintless: the Makefile is where they are defined, and they are found
// there. A developer adds one on a change; when the change is merged it is
// there for everyone, in no gate until someone puts it in one.
type Requirement struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	RunsOn   string `json:"runsOn,omitempty"`   // runner ID, in a gate only
	Detail   string `json:"detail,omitempty"`   // a note, or agent and model
	Duration string `json:"duration,omitempty"` // typical run time, suites only
	// The change that added this suite to the Makefile. Until that change is
	// merged the suite only exists on its branch, so it cannot be put in a
	// gate. Once it is in a gate it is no longer new, and this is cleared.
	AddedBy string `json:"addedBy,omitempty"`
	// Who gives an approval: anyone with the role, or the one person named.
	// Only one of them is set. With neither, a product owner approves.
	Role string `json:"role,omitempty"`
	User string `json:"user,omitempty"`
	// The test Sprintless comes with that this is, when it is one of them.
	Catalog string `json:"catalog,omitempty"`
	// Approvals: where whoever approves looks at the change first, when
	// that is an address of one's own, such as a staging website. {branch}
	// in it is the change's branch and {number} its pull request's number.
	// Empty, it is where Sprintless runs the change itself.
	PreviewURL string `json:"previewUrl,omitempty"`
}

// previewURL checks an address to look at a change at, and returns it as it
// is kept. Empty is none: the change is looked at where Sprintless runs it.
func previewURL(address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", nil
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	// What is filled in later is not what makes it an address.
	u, err := url.Parse(strings.NewReplacer("{branch}", "branch", "{number}", "1").Replace(address))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.ContainsAny(address, " \t\n") {
		return "", fmt.Errorf("The address to preview at is written as https://staging.example.com. {branch} and {number} in it become the change's branch and its pull request's number: %w", ErrInvalid)
	}
	return address, nil
}

// previewAt is the address an approval's own preview is at for a change.
func (r Requirement) previewAt(it Item) string {
	if r.PreviewURL == "" {
		return ""
	}
	// A branch is made fit for a host name, the way those who deploy branches do.
	branch := strings.Trim(regexp.MustCompile(`[^a-z0-9-]+`).ReplaceAllString(strings.ToLower(it.Branch), "-"), "-")
	return strings.NewReplacer("{branch}", branch, "{number}", strings.TrimPrefix(it.Ref, "#")).Replace(r.PreviewURL)
}

// approver returns who gives an approval: the person, or else the role.
func (r Requirement) approver() (role, user string) {
	if r.User != "" {
		return "", r.User
	}
	if r.Role == "" {
		return RoleOwner, ""
	}
	return r.Role, ""
}

// Step is an environment, an action or a gate.
type Step struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	Name         string        `json:"name"`
	Version      string        `json:"version,omitempty"`      // environments
	URL          string        `json:"url,omitempty"`          // environments
	Developer    bool          `json:"developer,omitempty"`    // actions: the developer is present
	Local        bool          `json:"local,omitempty"`        // gates: part of local development, so only on the developer's machine
	Requirements []Requirement `json:"requirements,omitempty"` // gates
	RunsOn       string        `json:"runsOn,omitempty"`       // actions: the runner that carries it out
	Fixed        bool          `json:"fixed,omitempty"`        // actions: can only happen where it is
	From         string        `json:"from,omitempty"`         // actions: the environment the code comes from
	To           string        `json:"to,omitempty"`           // actions: the environment it delivers to
	Detail       string        `json:"detail,omitempty"`       // actions: how it is done; environments: a note
	// Environments: the branch whatever hosts it deploys from, such as Netlify
	// or Vercel. Actions: the branch they move to release to such an environment.
	Branch string `json:"branch,omitempty"`
	// Environments: what one that is a subsite on Netlify remembers.
	Subsite *Subsite `json:"subsite,omitempty"`
	// Environments: what one that is a site of its own on Netlify remembers.
	Site *HostedSite `json:"site,omitempty"`
	// Environments on Netlify: who can see it, when that is not everyone.
	Access string `json:"access,omitempty"`
	Builds bool   `json:"builds,omitempty"` // actions: makes a build and gives it the next version
	// Environments: how the latest release to it is going.
	Deploy *Deploy `json:"deploy,omitempty"`
	Merges bool    `json:"merges,omitempty"` // actions: merges the pull request on GitHub
}

// Runner is a place that does work: it runs tests and carries out actions.
type Runner struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	Developer bool   `json:"developer,omitempty"` // only usable while the developer is present
	Reviews   bool   `json:"reviews,omitempty"`   // AI agents can run here
}

// Result is the outcome of one requirement for one item.
type Result struct {
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
	Log     string `json:"log,omitempty"` // what the test printed
	// Where and on what it ran, as whoever ran it tells.
	Commit  string `json:"commit,omitempty"`
	Machine string `json:"machine,omitempty"`
	By      string `json:"by,omitempty"`
	// The number of the latest time the test was asked to run again, if it
	// was. It stays with the result until the change moves on, so a runner
	// can tell the run that was asked for from the ones before it.
	Again int `json:"again,omitempty"`
}

// Run is one time a test was run for a change, passed or failed. A project
// keeps the latest runs of each test, so anyone can read afterwards how one
// went. Runs made on GitHub are kept by GitHub and are not among them.
type Run struct {
	ID            int    `json:"id"`
	RequirementID string `json:"requirementId"`
	Name          string `json:"name"`   // the test, as in make test-<name>
	ItemID        string `json:"itemId"` // the change it ran for
	Change        string `json:"change"` // what the change was called then
	Ref           string `json:"ref"`
	RunsOn        string `json:"runsOn,omitempty"` // the runner's name
	Result
	At time.Time `json:"at"`
}

// How many runs of each test a project keeps, and how much of what a run
// printed: the end of it, where a failure shows.
const (
	RunsKept = 30
	LogKept  = 60_000
)

// Item is a change on its way through the pipeline.
type Item struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`  // the shape it has now: branch, pr or release
	Title string `json:"title"` // the name the developer gave the change
	Ref   string `json:"ref"`   // branch name, pull request number or version
	// The branch the change is developed on. It keeps it when Ref moves on.
	Branch string `json:"branch,omitempty"`
	// The commit on the main branch the change was merged as.
	Commit string `json:"commit,omitempty"`
	Owner  string `json:"owner,omitempty"`
	About  string `json:"about,omitempty"` // the developer's description of the change
	// What the developer's machine has that the branch on GitHub does not,
	// as the sprintless tool on the machine reports it. Empty means clean.
	Unsynced string `json:"unsynced,omitempty"`
	// A draft is there to be looked at, not merged: it gets its preview and
	// its checks, but no gate lets it through until it is marked ready. A draft
	// is a Sprintless thing. GitHub only gets a pull request when it is ready.
	Draft bool `json:"draft,omitempty"`
	// Why GitHub would not do what the pipeline asked, when it would not.
	Problem string            `json:"problem,omitempty"`
	Gate    string            `json:"gateId"`
	Results map[string]Result `json:"results,omitempty"` // keyed by requirement ID
	// The gates it has been let through, the first one first, with how each
	// of their checks went.
	Journey []Passage `json:"journey,omitempty"`
}

// Passage is a gate a change was let through, and what the gate asked of it.
type Passage struct {
	GateID string    `json:"gateId"`
	Name   string    `json:"name"`
	At     time.Time `json:"at"`
	Checks []Check   `json:"checks"`
}

// How many of the gates a change went through are remembered.
const journeyKept = 30

// Check is a requirement together with its result for one item.
type Check struct {
	RequirementID string `json:"requirementId"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	RunsOn        string `json:"runsOn,omitempty"`
	Status        string `json:"status"`
	Summary       string `json:"summary,omitempty"`
	Log           string `json:"log,omitempty"`
	// The commit it ran on, as whoever ran it tells.
	Commit string `json:"commit,omitempty"`
	// Approvals: who gives it, a role or a person, and who gave it.
	Role string `json:"role,omitempty"`
	User string `json:"user,omitempty"`
	By   string `json:"by,omitempty"`
	// Approvals: the tests and reviews of the gate have not all passed yet,
	// so it cannot be given. A person approves what has passed everything else.
	Later bool `json:"later,omitempty"`
	// Approvals: the address of one's own to look at the change at, when
	// the approval names one.
	PreviewURL string `json:"previewUrl,omitempty"`
	// The test Sprintless comes with that this is, when it is one of them.
	Catalog string `json:"catalog,omitempty"`
}

// ItemView is an item evaluated against the gate it is waiting at.
type ItemView struct {
	Item
	State    string    `json:"state"`
	Checks   []Check   `json:"checks"`
	Features []Feature `json:"features"` // what the change covers
}

// Epic is a large piece of work, split into features. Both live in the task
// system (GitHub issues and sub-issues); Sprintless only shows them.
type Epic struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Ref      string    `json:"ref"`
	Features []Feature `json:"features"`
}

// Feature is one deliverable part of an epic.
type Feature struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Ref      string `json:"ref"`
	Status   string `json:"status"` // todo, doing or done
	Assignee string `json:"assignee,omitempty"`
	ItemID   string `json:"itemId,omitempty"` // the branch, pull request or release carrying it
	// What the issue carries on GitHub. Assignee is the first of Assignees.
	Assignees []string `json:"assignees,omitempty"`
	Labels    []Label  `json:"labels,omitempty"`
	Type      string   `json:"type,omitempty"`     // the organization's issue type, such as Bug
	Priority  string   `json:"priority,omitempty"` // the organization's issue field Priority
	Body      string   `json:"body,omitempty"`     // what is written under the title
	// Its place among the project's requirements, the most pressing first.
	// The order is something only Sprintless knows. 0 is not placed yet.
	Rank int `json:"rank,omitempty"`
}

// AssignedTo reports whether the feature is one of the person's.
func (f Feature) AssignedTo(name string) bool {
	return f.Assignee == name || slices.Contains(f.Assignees, name)
}

// Project is one repository and its pipeline.
type Project struct {
	ID      string
	Name    string
	Repo    string
	Members []string // people with access to the repository; only they see the project
	Tech    []string `json:",omitempty"` // what someone has said it is made of, as IDs of Techs
	// What its repository shows it is made of.
	TechFound []string `json:",omitempty"`
	// Who created the project. They decide who may see the secrets of its
	// environments, which are kept in the vault and not here.
	Creator        string                  `json:",omitempty"`
	SecretAccess   map[string]SecretAccess `json:",omitempty"` // per environment
	SecretVersions map[string]int          `json:",omitempty"` // per environment: how many times its secrets have changed
	Runners        []Runner                // drawn as layers, top to bottom
	Steps          []Step
	Unassigned     []Requirement // requirements that exist but are in no gate
	Items          []Item
	Epics          []Epic
	// The issues written as epics in Sprintless that have no sub-issues yet,
	// as "#12". GitHub does not tell them from other issues until they have.
	EpicRefs  []string          `json:",omitempty"`
	Checkouts map[string]string // which change is checked out on which developer machine
	// Per developer machine: whether the project's local server, make up,
	// is to run there, and whether it does.
	DevServers map[string]DevServer `json:",omitempty"`
	// The make commands every project answers to that this one lacks. While
	// any is missing, no change can be started.
	Missing []string
	// The template the project was started from, when Sprintless started it,
	// and the commit of the template it has everything from. TemplateHead is
	// the template's latest commit, as GitHub last said.
	// It has been given the check that it works from zero. Taken out of
	// the gate afterwards, the check is not put back.
	FromZero       bool   `json:",omitempty"`
	Template       string `json:",omitempty"`
	TemplateCommit string `json:",omitempty"`
	TemplateHead   string `json:",omitempty"`
	// What the project is there for, and how well each requirement serves
	// it, by the number of its issue.
	Purposes []Purpose      `json:",omitempty"`
	Fits     map[string]Fit `json:",omitempty"`
	// How another website takes requirements for the project from its users.
	Widget *Widget `json:",omitempty"`
	// The latest runs of each test, oldest first.
	Runs    []Run
	NextRun int
	// What has gone out to each environment, oldest first.
	Releases    []Release `json:",omitempty"`
	NextRelease int       `json:",omitempty"`

	forge Forge // GitHub, when the project is a real repository
	// The branches made here in a made-up project, which has no repository.
	demoBranches []string
}

// Forge is what Sprintless asks of GitHub.
type Forge interface {
	// Ahead counts the commits a branch has that the main branch does not,
	// and reports whether the branch is in the repository at all.
	Ahead(repo, branch string) (commits int, pushed bool, err error)
	// OpenPullRequest opens a pull request for a pushed branch and returns its number.
	OpenPullRequest(repo, branch, title, body string) (int, error)
	// ClosePullRequest closes a pull request without merging it. Its branch stays.
	ClosePullRequest(repo string, number int) error
	// DeleteBranch removes a branch from a repository. One that is not there
	// is removed already.
	DeleteBranch(name, branch string) error
	// Merge merges a pull request and returns the commit it became on the
	// main branch.
	Merge(repo string, number int) (string, error)
	// EnsureBranch makes a branch in a repository from its main branch, or
	// takes the one that is there, and returns the commit it is at.
	EnsureBranch(name, branch string) (string, error)
	// Branches returns the names of a repository's branches, and which of
	// them is its main branch.
	Branches(name string) (names []string, main string, err error)
	// MoveBranch moves a branch forward to a commit on the main branch. It
	// reports false when the branch has the commit already.
	MoveBranch(name, branch, commit string) (bool, error)
	// Snapshot reads what a repository in the organization looks like right now.
	Snapshot(name string) (Snapshot, error)
	// Create makes a new repository in the organization from a template there.
	Create(name, template string) error
	// Archive makes a repository read-only on GitHub. Everything in it is kept.
	Archive(name string) error
	// DeleteRepository deletes a repository on GitHub, with everything in
	// it. One that is not there is deleted already.
	DeleteRepository(name string) error
	// Readme returns what a repository says about itself in its README, or
	// nothing when it has none.
	Readme(name string) (string, error)
	// Head returns the latest commit on a repository's main branch.
	Head(name string) (string, error)
	// Tree returns the files a repository holds at a commit.
	Tree(name, commit string) (map[string]File, error)
	// Blob returns what a file in a repository holds.
	Blob(name, sha string) ([]byte, error)
	// CommitBranch makes a branch in a repository from a commit on its main
	// branch, with one commit on it that makes the changes.
	CommitBranch(name, branch, from, message string, changes []FileChange) error
	// Commit makes one commit of the changes on a repository's main branch,
	// on top of from, which must be its latest commit.
	Commit(name, from, message string, changes []FileChange) error
	// Organization returns the organization the repositories are in.
	Organization() string
	// IssueOptions returns what an issue in a repository can be given.
	IssueOptions(name string) (IssueOptions, error)
	// CreateIssue makes an issue in a repository and returns it.
	CreateIssue(name string, issue NewIssue) (Feature, error)
	// UpdateIssue changes an issue in a repository and returns it.
	UpdateIssue(name string, number int, edit IssueEdit) (Feature, error)
}

// File is a file in a repository at one commit. Two files hold the same when
// their SHA is the same, in any repository.
type File struct {
	SHA  string
	Mode string // 100644, or 100755 for one that can be run
}

// FileChange puts a file in a commit, or takes it out.
type FileChange struct {
	Path   string
	Mode   string
	Data   []byte
	Remove bool
	Had    string // the SHA of the file it replaces or removes, if there was one
	From   string // the SHA of the file whose content it is, where that is yet to be fetched
}

// ProjectView is what the website receives.
type ProjectView struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Repo    string   `json:"repo"`
	Members []string `json:"members"`
	Tech    []string `json:"tech"` // what it is made of: what its repository shows, and what someone has added
	// The part of it its repository shows, which nobody takes away.
	TechFound []string `json:"techFound"`
	// Secrets: who created the project and so decides, who may see and change
	// them per environment, and how many times each environment's have changed.
	Creator        string                  `json:"creator,omitempty"`
	SecretAccess   map[string]SecretAccess `json:"secretAccess"`
	SecretVersions map[string]int          `json:"secretVersions"`
	Runners        []Runner                `json:"runners"`
	Steps          []Step                  `json:"steps"`
	Unassigned     []Requirement           `json:"unassigned"`
	Items          []ItemView              `json:"items"`
	Epics          []Epic                  `json:"epics"`
	Checkouts      map[string]string       `json:"checkouts"`
	DevServers     map[string]DevServer    `json:"devServers"`
	Missing        []string                `json:"missing"`
	// The template the project was started from, and whether the template
	// has changed since the project last got everything from it.
	Template        string `json:"template,omitempty"`
	TemplateUpdated bool   `json:"templateUpdated,omitempty"`
	// What the project is there for, and how well each requirement serves
	// it, by the number of its issue: 10 is squarely within the purpose, 1
	// is scope creep.
	Purposes []Purpose      `json:"purposes"`
	Fits     map[string]Fit `json:"fits"`
	// How another website takes requirements for the project from its users.
	Widget WidgetView `json:"widget"`
}

// Evaluate decides whether the gate an item is waiting at lets it through.
func Evaluate(p *Project, it Item) ItemView {
	v := ItemView{Item: it, State: StateDone, Checks: []Check{}}
	g := p.gate(it.Gate)
	if g == nil {
		return v
	}
	failed, running, waiting := false, false, false
	// Whether every test and review of the gate has passed.
	checked := true
	for _, r := range g.Requirements {
		if r.Kind != KindApproval && it.Results[r.ID].Status != StatusPassed {
			checked = false
		}
	}
	for _, r := range approvalsLast(g.Requirements) {
		res, ok := it.Results[r.ID]
		if !ok {
			res = Result{Status: StatusWaiting}
		}
		switch res.Status {
		case StatusFailed:
			failed = true
		case StatusRunning:
			running = true
		case StatusPassed:
		default:
			waiting = true
		}
		// The pipeline is fetched often, so it only carries the end of what
		// a failed test printed. The whole of it is in the test's runs.
		log := ""
		if res.Status == StatusFailed {
			log = res.Log
			if len(log) > 8000 {
				log = "…" + strings.ToValidUTF8(log[len(log)-8000:], "")
			}
		}
		c := Check{
			RequirementID: r.ID, Kind: r.Kind, Name: r.Name, RunsOn: r.RunsOn,
			Status: res.Status, Summary: res.Summary, Log: log, Catalog: r.Catalog, Commit: res.Commit,
		}
		if r.Kind == KindApproval {
			c.Role, c.User = r.approver()
			c.By = res.By
			c.PreviewURL = r.previewAt(it)
			if res.Status != StatusPassed && !checked {
				c.Later = true
				c.Summary = "Given when the tests have passed"
			}
		}
		v.Checks = append(v.Checks, c)
	}
	switch {
	case failed:
		v.State = StateBlocked
	case running:
		v.State = StateRunning
	case waiting:
		v.State = StateWaiting
	case it.Draft:
		v.State = StateWaiting // everything is met, but it is not meant to be merged yet
	default:
		v.State = StateReady
	}
	return v
}

func (p *Project) view() ProjectView {
	p.approvalsLast()
	v := ProjectView{
		ID: p.ID, Name: p.Name, Repo: p.Repo,
		Members: p.Members, Runners: p.Runners, Steps: p.Steps, Unassigned: p.Unassigned,
		Items: make([]ItemView, 0, len(p.Items)),
		Epics: p.Epics, Checkouts: p.Checkouts, Missing: p.Missing,
		Template:        p.Template,
		TemplateUpdated: p.TemplateCommit != "" && p.TemplateHead != "" && p.TemplateHead != p.TemplateCommit,
	}
	if v.Missing == nil {
		v.Missing = []string{}
	}
	v.Purposes, v.Fits = slices.Clone(p.Purposes), map[string]Fit{}
	if v.Purposes == nil {
		v.Purposes = []Purpose{}
	}
	// Only what was given for the purpose and the requirement as they are now.
	for e := range p.Epics {
		for _, f := range p.Epics[e].Features {
			if fit, ok := p.Fits[f.Ref]; ok && fit.Print == fitPrint(p.Purposes, f) {
				v.Fits[f.Ref] = fit
			}
		}
	}
	v.Widget.Origins = []string{}
	if p.Widget != nil {
		v.Widget = WidgetView{Open: p.Widget.Open, KeyEnd: p.Widget.KeyEnd, Origins: append([]string{}, p.Widget.Origins...)}
	}
	v.Creator, v.SecretAccess, v.SecretVersions = p.Creator, p.SecretAccess, p.SecretVersions
	if v.SecretAccess == nil {
		v.SecretAccess = map[string]SecretAccess{}
	}
	if v.SecretVersions == nil {
		v.SecretVersions = map[string]int{}
	}
	v.Tech, v.TechFound = []string{}, []string{}
	for _, t := range Techs {
		found := slices.Contains(p.TechFound, t.ID)
		if found {
			v.TechFound = append(v.TechFound, t.ID)
		}
		if found || slices.Contains(p.Tech, t.ID) {
			v.Tech = append(v.Tech, t.ID)
		}
	}
	v.DevServers = maps.Clone(p.DevServers)
	if v.DevServers == nil {
		v.DevServers = map[string]DevServer{}
	}
	if v.Checkouts == nil {
		v.Checkouts = map[string]string{}
	}
	if v.Epics == nil {
		v.Epics = []Epic{}
	}
	if v.Unassigned == nil {
		v.Unassigned = []Requirement{}
	}
	for _, it := range p.Items {
		iv := Evaluate(p, it)
		iv.Features = []Feature{}
		for _, e := range p.Epics {
			for _, f := range e.Features {
				if f.ItemID == it.ID {
					iv.Features = append(iv.Features, f)
				}
			}
		}
		v.Items = append(v.Items, iv)
	}
	return v
}

func (p *Project) gate(id string) *Step {
	for i := range p.Steps {
		if s := &p.Steps[i]; s.Kind == StepGate && s.ID == id {
			return s
		}
	}
	return nil
}

// kind returns the kind of a requirement, wherever it is.
func (p *Project) kind(id string) (string, bool) {
	for _, s := range p.Steps {
		for _, r := range s.Requirements {
			if r.ID == id {
				return r.Kind, true
			}
		}
	}
	for _, r := range p.Unassigned {
		if r.ID == id {
			return r.Kind, true
		}
	}
	return "", false
}

// catalog returns which of the tests Sprintless comes with a requirement
// is, or nothing when it is the project's own.
func (p *Project) catalog(id string) string {
	for _, s := range p.Steps {
		for _, r := range s.Requirements {
			if r.ID == id {
				return r.Catalog
			}
		}
	}
	for _, r := range p.Unassigned {
		if r.ID == id {
			return r.Catalog
		}
	}
	return ""
}

// take removes a requirement from wherever it is and returns it.
func (p *Project) take(id string) (Requirement, bool) {
	for si := range p.Steps {
		for ri, r := range p.Steps[si].Requirements {
			if r.ID == id {
				p.Steps[si].Requirements = slices.Delete(slices.Clone(p.Steps[si].Requirements), ri, ri+1)
				return r, true
			}
		}
	}
	for i, r := range p.Unassigned {
		if r.ID == id {
			p.Unassigned = slices.Delete(slices.Clone(p.Unassigned), i, i+1)
			return r, true
		}
	}
	return Requirement{}, false
}

// canRun reports whether the work of a gate or an action can be done on the runner.
func (p *Project) canRun(g *Step, runnerID string) bool {
	return p.canPlace(g, runnerID, "")
}

// canPlace reports whether a requirement of the given kind can be met on the
// runner when it is in gate g.
func (p *Project) canPlace(g *Step, runnerID, kind string) bool {
	for _, r := range p.Runners {
		if r.ID != runnerID {
			continue
		}
		switch {
		case g.Local && !r.Developer, !g.Local && r.Developer && !g.Developer:
			return false
		case kind == KindReview:
			return r.Reviews
		case kind == KindApproval:
			// For now a person's approval is only given on the Sprintless server.
			return r.ID == RunnerSprintless
		}
		return true
	}
	return false
}

// advance lets every item through the gates it has met, as far as it gets.
// Local development is the exception: a change leaves it when its developer
// opens a pull request, not by itself.
func (p *Project) advance() {
	for i := range p.Items {
		it := &p.Items[i]
		for Evaluate(p, *it).State == StateReady && !p.gate(it.Gate).Local {
			// When GitHub will not do it, the change stays where it is and says why.
			if err := p.act(it); err != nil {
				it.Problem = err.Error()
				break
			}
			it.Problem = ""
			p.pass(it)
		}
	}
}

// act asks GitHub to do what happens behind the gate an item is at: merge its
// pull request, and move the branch an environment is deployed from.
func (p *Project) act(it *Item) error {
	at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == it.Gate })
	return p.actFrom(it, at, false)
}

// actFrom asks GitHub to do what happens behind a step, up to the next
// gate. With held, an environment whose branch holds the commit already
// says so too: it is where the commit is released, moved or not.
func (p *Project) actFrom(it *Item, at int, held bool) error {
	if p.forge == nil {
		return nil
	}
	for _, s := range p.Steps[at+1:] {
		switch {
		case s.Kind == StepGate:
			return nil
		case s.Kind != StepAction:
		case s.Merges && it.Kind == "pr":
			var n int
			if _, err := fmt.Sscanf(it.Ref, "#%d", &n); err != nil {
				return fmt.Errorf("%q has no pull request on GitHub", it.Title)
			}
			commit, err := p.forge.Merge(p.Repo, n)
			if err != nil {
				return err
			}
			it.Commit = commit
		case s.Branch != "":
			if it.Commit == "" {
				return fmt.Errorf("Sprintless does not know which commit %q was merged as, so it cannot be released to the branch %s", it.Title, s.Branch)
			}
			moved, err := p.forge.MoveBranch(p.ID, s.Branch, it.Commit)
			if err != nil {
				return err
			}
			// Written down either way: the change is let through to the
			// environment now, also where a later one took it there.
			release := p.released(it, s.To, Evaluate(p, *it).Checks, !moved && !held)
			// A branch that was further ahead already holds the change.
			if moved || held {
				for i := range p.Steps {
					if p.Steps[i].Kind == StepEnvironment && p.Steps[i].ID == s.To {
						p.Steps[i].Version = short(it.Commit)
						// What hosts it starts on the commit when the branch moves.
						if moved {
							release.State = p.deploying(&p.Steps[i], it.Commit, release.ID)
						}
					}
				}
			}
		}
	}
	return nil
}

// short is a commit the way people write one.
func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// number gives a change its pull request: a real one on GitHub when the
// project is a real repository, the next number otherwise.
func (p *Project) number(it *Item) error {
	if p.forge == nil {
		it.Ref = p.nextPullRequest()
		return nil
	}
	body := it.About
	for _, e := range p.Epics {
		for _, f := range e.Features {
			if f.ItemID == it.ID {
				body += "\n\nCloses " + f.Ref
			}
		}
	}
	n, err := p.forge.OpenPullRequest(p.Repo, it.Branch, it.Title, strings.TrimSpace(body))
	if err != nil {
		return err
	}
	it.Ref = fmt.Sprintf("#%d", n)
	return nil
}

func (p *Project) item(id string) (*Item, error) {
	for i := range p.Items {
		if p.Items[i].ID == id {
			return &p.Items[i], nil
		}
	}
	return nil, fmt.Errorf("change %q: %w", id, ErrNotFound)
}

// pass takes an item through the gate it is at: the actions behind the gate
// happen, and the item stops at the next gate, or is done if there is none.
func (p *Project) pass(it *Item) {
	at := slices.IndexFunc(p.Steps, func(s Step) bool { return s.Kind == StepGate && s.ID == it.Gate })
	it.Journey = append(it.Journey, Passage{GateID: it.Gate, Name: p.Steps[at].Name, At: time.Now().UTC(), Checks: Evaluate(p, *it).Checks})
	if len(it.Journey) > journeyKept {
		it.Journey = it.Journey[len(it.Journey)-journeyKept:]
	}
	// It has left the developer's machine.
	maps.DeleteFunc(p.Checkouts, func(_, id string) bool { return id == it.ID })
	p.settle(it, at)
}

// settle puts an item where it comes to rest behind a step: at the next
// gate, or done if there is none, in the shape the actions on the way give it.
func (p *Project) settle(it *Item, at int) {
	it.Gate, it.Results = "", map[string]Result{}
	for _, s := range p.Steps[at+1:] {
		switch {
		case s.Kind == StepGate:
			it.Gate = s.ID
			return
		case s.Kind != StepAction:
		case s.From != "": // the branch leaves its environment as a pull request
			it.Kind = "pr"
		case s.Builds:
			it.Kind, it.Ref = "release", p.nextVersion()
		case s.Merges:
			// Merged without a version of its own, it goes by its commit.
			it.Kind = "release"
			if it.Commit != "" {
				it.Ref = short(it.Commit)
			}
		case s.Branch != "" && p.forge != nil:
			// What the branch is at was recorded when GitHub moved it.
		case s.To != "" && it.Kind == "release":
			for i := range p.Steps {
				if p.Steps[i].Kind == StepEnvironment && p.Steps[i].ID == s.To {
					p.Steps[i].Version = it.Ref
				}
			}
			// The gates it was let through are on its journey by now.
			p.released(it, s.To, nil, false)
		}
	}
}

func (p *Project) nextPullRequest() string {
	highest := 0
	for _, it := range p.Items {
		var n int
		if _, err := fmt.Sscanf(it.Ref, "#%d", &n); err == nil && n > highest {
			highest = n
		}
	}
	return fmt.Sprintf("#%d", highest+1)
}

// nextVersion is one patch above the highest version in use. Nobody picks a
// version by hand: builds are numbered in the order they are merged.
func (p *Project) nextVersion() string {
	var best [3]int
	consider := func(v string) {
		var n [3]int
		if _, err := fmt.Sscanf(v, "v%d.%d.%d", &n[0], &n[1], &n[2]); err == nil && slices.Compare(n[:], best[:]) > 0 {
			best = n
		}
	}
	for _, s := range p.Steps {
		consider(s.Version)
	}
	for _, it := range p.Items {
		consider(it.Ref)
	}
	return fmt.Sprintf("v%d.%d.%d", best[0], best[1], best[2]+1)
}

// Errors returned by the store.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	// ErrForbidden is for what a person may not do, though it can be done.
	ErrForbidden = errors.New("forbidden")
)

// Store keeps the projects in memory. It will be backed by a database later.
type Store struct {
	mu       sync.Mutex
	projects []*Project
	people   []Person
	heard    map[string]time.Time // per machine: when its sprintless tool last said it was there
	nextID   int
	// Demo is true when the projects are made up and have no repository on GitHub.
	Demo bool
	// Forge is GitHub, when the projects are real repositories.
	Forge Forge
	// Git is what a developer's machine puts before owner/name.git to fetch a
	// repository. Empty is GitHub; it is set when something stands in for it.
	Git string
	// Path is the file everything is kept in between runs. Empty keeps nothing.
	Path string
	// Vault is where the secrets of environments are kept.
	Vault *vault.Vault
	// Who is in the organization, as GitHub last said. Nil before it has.
	members []string
	// The organization's repositories, as GitHub last said. A repository is
	// only a project once an administrator has added it.
	repos []Repository
	// The key AI reviews and agents are paid with. Only an administrator
	// sets it, and it is never shown again.
	anthropicKey string
	backupDays   int // how many days backups of the repositories are kept; 0 is not set
	previewMax   int // how many changes are shown running at a time; 0 is not set
	setupBackup  SetupBackup
	// What a request for change is called everywhere people see one; empty
	// is DefaultChangeTerm.
	changeTerm string
	// Only templates made for Sprintless can be started from, when an
	// administrator has said so.
	sprintlessOnly bool
	// The key one website works with every project by: see Portal.
	portal *Portal
	// Hosting is Netlify, when the projects are real repositories.
	Hosting Hosting
	// The accounts on Netlify an administrator has added, with their tokens.
	netlify []Netlify
	// Cloud is Hetzner, where expansion machines are made, when the
	// projects are real repositories.
	Cloud Cloud
	// The token for Hetzner an administrator has added, and the machines
	// that were made with it.
	hetzner    string
	expansions []Expansion
	// What the repositories say about themselves, kept for a while so GitHub
	// is not asked every time someone opens the front page or picks a template.
	readmes map[string]readme
	// The documents of the projects, kept for a while for the same reason.
	docs map[string]docsKept
	// The projects that were taken out of Sprintless since it started. What
	// GitHub was asked about one before it went does not bring it back.
	removed map[string]bool
}

// InOrganization reports whether the person was a member of the organization
// the last time GitHub was asked.
func (s *Store) InOrganization(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.members, name)
}

// Person is someone who uses Sprintless. A developer can have several machines.
type Person struct {
	Name     string   `json:"name"`
	Machines []string `json:"machines"`
	// The machines whose sprintless tool has been heard from just now. It is
	// worked out when asked for and never kept.
	Online []string `json:"online,omitempty"`
	Admin  bool     `json:"admin,omitempty"` // an administrator may do everything
	// What the person may do, set by an administrator: any of the Role values.
	Roles []string `json:"roles,omitempty"`
	// Server is the one of the machines that is no machine of theirs: a
	// development environment the Sprintless server keeps for them, in a
	// container. Empty until they have asked for one.
	Server string `json:"server,omitempty"`
}

// The roles a person can have. An administrator has them all.
const (
	RoleDeveloper = "developer" // starts changes and opens pull requests
	RoleDevOps    = "devops"    // changes the pipeline and where things run
	RoleOwner     = "owner"     // approves what waits at a gate
)

// Roles is every role, in the order they are shown.
var Roles = []string{RoleDeveloper, RoleDevOps, RoleOwner}

// May reports whether the person has one of the roles. An administrator does.
func (p Person) May(roles ...string) bool {
	return p.Admin || slices.ContainsFunc(roles, func(r string) bool { return slices.Contains(p.Roles, r) })
}

// SetRoles is an administrator deciding what a person may do. There is
// always at least one administrator.
func (s *Store) SetRoles(name string, roles []string, admin bool) ([]Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.people, func(p Person) bool { return p.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("person %q: %w", name, ErrNotFound)
	}
	kept := []string{}
	for _, r := range Roles {
		if slices.Contains(roles, r) {
			kept = append(kept, r)
		}
	}
	if len(kept) != len(roles) {
		return nil, fmt.Errorf("The roles are %s: %w", strings.Join(Roles, ", "), ErrInvalid)
	}
	others := slices.ContainsFunc(s.people, func(p Person) bool { return p.Admin && p.Name != name })
	if !admin && s.people[i].Admin && !others {
		return nil, fmt.Errorf("%s is the only administrator. Make someone else one first: %w", name, ErrInvalid)
	}
	s.people[i].Roles, s.people[i].Admin = kept, admin
	s.save()
	return s.peopleNow(), nil
}

// AnthropicKey returns the key AI reviews and agents are paid with.
func (s *Store) AnthropicKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.anthropicKey
}

// SetAnthropicKey replaces the key. An empty key removes it.
func (s *Store) SetAnthropicKey(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anthropicKey = strings.TrimSpace(key)
	s.save()
}

// DefaultChangeTerm is what a request for change is called until an
// administrator says otherwise. GitHub calls it a pull request.
const DefaultChangeTerm = "change request"

// ChangeTerm returns what a request for change is called, in small letters
// and singular, such as change request.
func (s *Store) ChangeTerm() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changeTerm == "" {
		return DefaultChangeTerm
	}
	return s.changeTerm
}

// Words says text that is written with pull request in it with term, the
// name picked for a request for change, instead.
func Words(text, term string) string {
	if term == "" {
		term = DefaultChangeTerm
	}
	text = strings.ReplaceAll(text, "pull request", term)
	return strings.ReplaceAll(text, "Pull request", strings.ToUpper(term[:1])+term[1:])
}

// SetChangeTerm is an administrator naming a request for change. An empty
// name goes back to DefaultChangeTerm.
func (s *Store) SetChangeTerm(term string) error {
	term = strings.Join(strings.Fields(term), " ")
	if len(term) > 40 {
		return fmt.Errorf("Keep it to 40 letters or fewer: %w", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.EqualFold(term, DefaultChangeTerm) {
		term = ""
	}
	s.changeTerm = term
	s.save()
	return nil
}

// SprintlessTemplatesOnly reports whether a new project can only be started
// from a template made for Sprintless: one that carries TemplateTopic.
func (s *Store) SprintlessTemplatesOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sprintlessOnly
}

// SetSprintlessTemplatesOnly is an administrator saying whether the other
// templates can be started from too.
func (s *Store) SetSprintlessTemplatesOnly(only bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sprintlessOnly = only
	s.save()
}

// PreviewMax returns how many changes an administrator has said are shown
// running at a time, or 0 when nobody has said.
func (s *Store) PreviewMax() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.previewMax
}

// SetPreviewMax says how many changes are shown running at a time.
func (s *Store) SetPreviewMax(n int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n < 1 || n > 100 {
		return fmt.Errorf("Between 1 and 100 changes are shown running at a time: %w", ErrInvalid)
	}
	s.previewMax = n
	s.save()
	return nil
}

// BackupDays returns how many days the backups of the repositories are kept,
// or 0 when nobody has said.
func (s *Store) BackupDays() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.backupDays
}

// SetBackupDays says how many days the backups are kept.
func (s *Store) SetBackupDays(days int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if days < 1 || days > 3650 {
		return fmt.Errorf("Backups are kept for at least one day, and at most ten years: %w", ErrInvalid)
	}
	s.backupDays = days
	s.save()
	return nil
}

// SignIn records that the person has signed in and returns them. The first
// person to sign in becomes the administrator.
func (s *Store) SignIn(name string) Person {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.people, func(p Person) bool { return p.Name == name })
	if i < 0 {
		s.people = append(s.people, Person{Name: name, Machines: []string{}})
		i = len(s.people) - 1
	}
	if !slices.ContainsFunc(s.people, func(p Person) bool { return p.Admin }) {
		s.people[i].Admin = true
		s.save()
	}
	return s.people[i]
}

// Person returns the person with the name, if Sprintless knows them.
func (s *Store) Person(name string) (Person, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.people, func(p Person) bool { return p.Name == name })
	if i < 0 {
		return Person{}, false
	}
	return s.people[i], true
}

// Member reports whether the person has access to the project's repository.
func (s *Store) Member(projectID, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	return err == nil && slices.Contains(p.Members, name)
}

// People returns everyone, with their machines.
func (s *Store) People() []Person {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peopleNow()
}

// How long a machine counts as online after its tool was last heard from.
// The tool says so every few seconds.
const onlineFor = 20 * time.Second

// peopleNow is everyone, with the machines that are online right now. Made-up
// people have no tool running, so their first machine is shown as online.
func (s *Store) peopleNow() []Person {
	out := slices.Clone(s.people)
	for i, p := range out {
		out[i].Online = nil
		for j, m := range p.Machines {
			if s.Demo && j == 0 || time.Since(s.heard[m]) < onlineFor && !s.heard[m].IsZero() {
				out[i].Online = append(out[i].Online, m)
			}
		}
	}
	return out
}

// AddMachine records that a machine is one of the person's. The sprintless
// tool does this when it is connected on a new machine.
func (s *Store) AddMachine(person, machine string) ([]Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return nil, fmt.Errorf("A machine needs a name: %w", ErrInvalid)
	}
	for i, p := range s.people {
		if p.Name != person {
			if slices.Contains(p.Machines, machine) {
				return nil, fmt.Errorf("%q is already %s's machine: %w", machine, p.Name, ErrInvalid)
			}
			continue
		}
		if !slices.Contains(p.Machines, machine) {
			s.people[i].Machines = append(slices.Clone(p.Machines), machine)
			s.save()
		}
		if s.heard == nil {
			s.heard = map[string]time.Time{}
		}
		s.heard[machine] = time.Now()
		return s.peopleNow(), nil
	}
	return nil, fmt.Errorf("person %q: %w", person, ErrNotFound)
}

// Owner returns whose machine it is, or nothing when nobody has one called that.
func (s *Store) Owner(machine string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.people {
		if slices.Contains(p.Machines, machine) {
			return p.Name
		}
	}
	return ""
}

// ServerMachine returns the name of the development environment the server
// keeps for a person, and makes it one of their machines when it is not yet.
func (s *Store) ServerMachine(person string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.people, func(p Person) bool { return p.Name == person })
	if i < 0 {
		return "", fmt.Errorf("person %q: %w", person, ErrNotFound)
	}
	if s.people[i].Server != "" {
		return s.people[i].Server, nil
	}
	name := "server-" + strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(person), "-"), "-")
	// A name somebody's own machine has is left to them.
	for n := 2; slices.ContainsFunc(s.people, func(p Person) bool { return slices.Contains(p.Machines, name) }); n++ {
		name = fmt.Sprintf("server-%s-%d", strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(person), "-"), "-"), n)
	}
	s.people[i].Machines = append(slices.Clone(s.people[i].Machines), name)
	s.people[i].Server = name
	s.save()
	return name, nil
}

// owns reports whether the machine is one of the person's.
func (s *Store) owns(person, machine string) bool {
	return slices.ContainsFunc(s.people, func(p Person) bool { return p.Name == person && slices.Contains(p.Machines, machine) })
}

func (s *Store) project(id string) (*Project, error) {
	for _, p := range s.projects {
		if p.ID == id {
			p.forge = s.Forge
			return p, nil
		}
	}
	return nil, fmt.Errorf("project %q: %w", id, ErrNotFound)
}

// Projects returns every project, evaluated.
func (s *Store) Projects() []ProjectView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ProjectView, 0, len(s.projects))
	for _, p := range s.projects {
		out = append(out, p.view())
	}
	return out
}

// Move puts a requirement at the end of a gate, on the runner it will be met
// on there. An empty gateID takes the requirement out of the pipeline.
func (s *Store) Move(projectID, reqID, gateID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	var g *Step
	if gateID != "" {
		if g = p.gate(gateID); g == nil {
			return ProjectView{}, fmt.Errorf("gate %q: %w", gateID, ErrNotFound)
		}
	}
	kind, ok := p.kind(reqID)
	if !ok {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	if g != nil && !p.canPlace(g, runsOn, kind) {
		return ProjectView{}, fmt.Errorf("That cannot be on %q in the gate %q: %w", runsOn, g.Name, ErrInvalid)
	}
	if c, ok := CatalogEntry(p.catalog(reqID)); ok && g != nil && c.RunsOn != "" && c.RunsOn != runsOn {
		return ProjectView{}, fmt.Errorf("%q can only be on the Sprintless server: %w", c.Name, ErrInvalid)
	}
	if by := p.unmerged(reqID); g != nil && by != nil {
		return ProjectView{}, fmt.Errorf("That test only exists on the change %q. It can be put in a gate once the change is merged: %w", by.Title, ErrInvalid)
	}
	r, _ := p.take(reqID)
	if g != nil {
		r.RunsOn, r.AddedBy = runsOn, ""
		g.Requirements = append(slices.Clone(g.Requirements), r)
	} else {
		r.RunsOn = ""
		p.Unassigned = append(p.Unassigned, r)
	}
	p.advance()
	return p.view(), nil
}

// What is left of a name when it is made into a branch name.
var notBranchSafe = regexp.MustCompile(`[^a-z0-9]+`)

// Change is what a developer fills in to start a change.
type Change struct {
	Name     string   `json:"name"`
	About    string   `json:"about"`
	Owner    string   `json:"owner"`
	Machine  string   `json:"machine"`  // where it is started, and checked out
	Features []string `json:"features"` // feature IDs, all assigned to the owner
}

// Start begins a change: a branch named after it, checked out on the machine
// it was started on, covering features assigned to its owner and waiting at
// the local checks.
func (s *Store) Start(projectID string, c Change) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if len(p.Missing) > 0 {
		return ProjectView{}, fmt.Errorf("%s is not ready for Sprintless yet. Its Makefile lacks: %s: %w", p.Name, strings.Join(p.Missing, ", "), ErrInvalid)
	}
	name := strings.TrimSpace(c.Name)
	branch := strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if branch == "" {
		return ProjectView{}, fmt.Errorf("A change needs a name: %w", ErrInvalid)
	}
	if slices.ContainsFunc(p.Items, func(it Item) bool { return it.Ref == branch }) {
		return ProjectView{}, fmt.Errorf("There is already a change on the branch %q: %w", branch, ErrInvalid)
	}
	if !s.owns(c.Owner, c.Machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of %s's machines: %w", c.Machine, c.Owner, ErrInvalid)
	}
	local := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepGate && st.Local })
	if local < 0 {
		return ProjectView{}, fmt.Errorf("This pipeline has no local checks to start at: %w", ErrInvalid)
	}
	// Check every feature before taking any, so a refusal changes nothing.
	var features []*Feature
	for _, id := range c.Features {
		f := p.feature(id)
		switch {
		case f == nil:
			return ProjectView{}, fmt.Errorf("feature %q: %w", id, ErrNotFound)
		case f.ItemID != "" || f.Status == "done":
			return ProjectView{}, fmt.Errorf("%s %q is already done or part of another change: %w", f.Ref, f.Title, ErrInvalid)
		}
		features = append(features, f)
	}
	s.nextID++
	it := Item{
		ID: fmt.Sprintf("change-%d", s.nextID), Kind: "branch", Title: name, Ref: branch, Branch: branch,
		Owner: c.Owner, About: strings.TrimSpace(c.About), Gate: p.Steps[local].ID, Results: map[string]Result{},
	}
	for _, f := range features {
		f.ItemID, f.Status = it.ID, "doing"
	}
	p.Items = append(p.Items, it)
	p.checkOut(c.Machine, it.ID)
	p.advance()
	return p.view(), nil
}

func (p *Project) checkOut(machine, itemID string) {
	if p.Checkouts == nil {
		p.Checkouts = map[string]string{}
	}
	p.Checkouts[machine] = itemID
}

// Checkout switches a developer's machine to a change in local development.
// It can be anyone's: several people can work on the same branch, each on
// their own machine. by is who asks, empty on a server nobody signs in to;
// it has to be the machine's owner.
func (s *Store) Checkout(projectID, machine, itemID, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == itemID })
	if i < 0 {
		return ProjectView{}, fmt.Errorf("change %q: %w", itemID, ErrNotFound)
	}
	it := p.Items[i]
	if g := p.gate(it.Gate); g == nil || !g.Local {
		return ProjectView{}, fmt.Errorf("%q is no longer a local change: %w", it.Title, ErrInvalid)
	}
	owner := slices.IndexFunc(s.people, func(x Person) bool { return slices.Contains(x.Machines, machine) })
	switch {
	case owner < 0:
		return ProjectView{}, fmt.Errorf("Sprintless does not know a machine called %q: %w", machine, ErrInvalid)
	case by != "" && s.people[owner].Name != by:
		return ProjectView{}, fmt.Errorf("%q is not one of your machines: %w", machine, ErrInvalid)
	case len(p.Members) > 0 && !slices.Contains(p.Members, s.people[owner].Name):
		return ProjectView{}, fmt.Errorf("%s has no access to %s: %w", s.people[owner].Name, p.Name, ErrInvalid)
	}
	p.checkOut(machine, itemID)
	return p.view(), nil
}

// Features returns the requirements of a project with the given ids, in the
// order they are asked for.
func (s *Store) Features(projectID string, ids []string) ([]Feature, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	var out []Feature
	for _, id := range ids {
		f := p.feature(id)
		if f == nil {
			return nil, fmt.Errorf("requirement %q: %w", id, ErrNotFound)
		}
		out = append(out, *f)
	}
	return out, nil
}

func (p *Project) feature(id string) *Feature {
	for e := range p.Epics {
		for f := range p.Epics[e].Features {
			if p.Epics[e].Features[f].ID == id {
				return &p.Epics[e].Features[f]
			}
		}
	}
	return nil
}

// unmerged returns the change a requirement was added by, if that change has
// not been merged yet. Until then the suite is not on the main branch.
func (p *Project) unmerged(reqID string) *Item {
	for _, r := range p.Unassigned {
		if r.ID != reqID || r.AddedBy == "" {
			continue
		}
		for i := range p.Items {
			if it := &p.Items[i]; it.ID == r.AddedBy && it.Kind != "release" {
				return it
			}
		}
	}
	return nil
}

// Approve records a person's approval of an item at the gate it is waiting
// at. An approval is given by the person it names, or by anyone with the role
// it names. An empty by is a server nobody signs in to, where anyone may.
func (s *Store) Approve(projectID, itemID, reqID, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	i := slices.IndexFunc(p.Items, func(it Item) bool { return it.ID == itemID })
	if i < 0 {
		return ProjectView{}, fmt.Errorf("item %q: %w", itemID, ErrNotFound)
	}
	it := &p.Items[i]
	g := p.gate(it.Gate)
	at := -1
	if g != nil {
		at = slices.IndexFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID && r.Kind == KindApproval })
	}
	if at < 0 {
		return ProjectView{}, fmt.Errorf("%s is not waiting for that approval: %w", it.Ref, ErrInvalid)
	}
	for _, r := range g.Requirements {
		if r.Kind != KindApproval && it.Results[r.ID].Status != StatusPassed {
			return ProjectView{}, fmt.Errorf("%s can be approved once %s has passed. Approvals come after the tests: %w", it.Ref, r.Name, ErrInvalid)
		}
	}
	res := Result{Status: StatusPassed, Summary: "Approved", By: by}
	if by != "" {
		role, user := g.Requirements[at].approver()
		who := slices.IndexFunc(s.people, func(x Person) bool { return x.Name == by })
		switch {
		case user != "" && user != by:
			return ProjectView{}, fmt.Errorf("Only %s can give that approval: %w", user, ErrForbidden)
		case user == "" && (who < 0 || !s.people[who].May(role)):
			return ProjectView{}, fmt.Errorf("That approval is given by someone with the role %s: %w", role, ErrForbidden)
		}
		res.Summary = "Approved by " + by
	}
	if it.Results == nil {
		it.Results = map[string]Result{}
	}
	it.Results[reqID] = res
	p.advance()
	return p.view(), nil
}

// approval checks who is to give an approval and returns it as it is kept:
// a role, or a person with access to the project. With neither, a product
// owner approves.
func (s *Store) approval(p *Project, role, user string) (string, string, error) {
	role, user = strings.TrimSpace(role), strings.TrimSpace(user)
	switch {
	case role != "" && user != "":
		return "", "", fmt.Errorf("An approval is given by a role or by one person, not both: %w", ErrInvalid)
	case user != "":
		if !slices.ContainsFunc(s.people, func(x Person) bool { return x.Name == user }) || !slices.Contains(p.Members, user) {
			return "", "", fmt.Errorf("%s is not someone with access to %s: %w", user, p.Name, ErrInvalid)
		}
		return "", user, nil
	case role == "":
		return RoleOwner, "", nil
	case !slices.Contains(Roles, role):
		return "", "", fmt.Errorf("The roles are %s: %w", strings.Join(Roles, ", "), ErrInvalid)
	}
	return role, "", nil
}

// SetApprover changes who gives an approval, wherever the approval is. What
// has been approved already stays approved.
func (s *Store) SetApprover(projectID, reqID, role, user, preview string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	var req *Requirement
	for si := range p.Steps {
		for ri := range p.Steps[si].Requirements {
			if r := &p.Steps[si].Requirements[ri]; r.ID == reqID {
				req = r
			}
		}
	}
	for i := range p.Unassigned {
		if r := &p.Unassigned[i]; r.ID == reqID {
			req = r
		}
	}
	if req == nil {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	if req.Kind != KindApproval {
		return ProjectView{}, fmt.Errorf("%q is not an approval: %w", req.Name, ErrInvalid)
	}
	if role, user, err = s.approval(p, role, user); err != nil {
		return ProjectView{}, err
	}
	if preview, err = previewURL(preview); err != nil {
		return ProjectView{}, err
	}
	req.Role, req.User, req.PreviewURL = role, user, preview
	return p.view(), nil
}

// Place moves an action to the runner that will carry it out.
func (s *Store) Place(projectID, actionID, runsOn string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	for i := range p.Steps {
		a := &p.Steps[i]
		if a.Kind != StepAction || a.ID != actionID {
			continue
		}
		if a.Fixed && a.RunsOn != runsOn {
			return ProjectView{}, fmt.Errorf("%q can only happen where it is: %w", a.Name, ErrInvalid)
		}
		if !p.canRun(a, runsOn) {
			return ProjectView{}, fmt.Errorf("%q cannot be done on %q: %w", a.Name, runsOn, ErrInvalid)
		}
		a.RunsOn = runsOn
		return p.view(), nil
	}
	return ProjectView{}, fmt.Errorf("action %q: %w", actionID, ErrNotFound)
}

// A test is named after its make target.
var suiteName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Add creates a requirement outside the pipeline, ready to be put in a gate.
// Kind and Name are needed; Detail and Duration are optional.
func (s *Store) Add(projectID string, r Requirement) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	r = Requirement{
		Kind: r.Kind, Name: strings.TrimSpace(r.Name),
		Detail: strings.TrimSpace(r.Detail), Duration: strings.TrimSpace(r.Duration),
		Role: r.Role, User: r.User, PreviewURL: r.PreviewURL,
	}
	if r.Kind != KindApproval {
		r.Role, r.User, r.PreviewURL = "", "", ""
	} else if r.PreviewURL, err = previewURL(r.PreviewURL); err != nil {
		return ProjectView{}, err
	} else if r.Role, r.User, err = s.approval(p, r.Role, r.User); err != nil {
		return ProjectView{}, err
	}
	switch r.Kind {
	case KindSuite:
		if !suiteName.MatchString(r.Name) {
			return ProjectView{}, fmt.Errorf("A test is named after its make target, so use only lower-case letters, digits and dashes: %w", ErrInvalid)
		}
		if _, exists := p.kind(r.Name); exists {
			return ProjectView{}, fmt.Errorf("There is already a test called %q: %w", r.Name, ErrInvalid)
		}
		r.ID = r.Name
	case KindApproval, KindReview:
		if r.Name == "" {
			return ProjectView{}, fmt.Errorf("It needs a name: %w", ErrInvalid)
		}
		s.nextID++
		r.ID, r.Duration = fmt.Sprintf("new-%d", s.nextID), ""
	default:
		return ProjectView{}, fmt.Errorf("kind %q: %w", r.Kind, ErrInvalid)
	}
	p.Unassigned = append(p.Unassigned, r)
	return p.view(), nil
}

// Delete removes a requirement for good, wherever it is.
func (s *Store) Delete(projectID, reqID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if _, ok := p.take(reqID); !ok {
		return ProjectView{}, fmt.Errorf("requirement %q: %w", reqID, ErrNotFound)
	}
	p.advance()
	return p.view(), nil
}

// OpenPullRequest takes a change out of local development: its branch becomes
// a pull request and waits at the next gate. As a draft it can be looked at
// and tested there, but it is not merged until it is marked ready.
func (s *Store) OpenPullRequest(projectID, itemID string, draft bool) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(it.Gate)
	if g == nil || !g.Local {
		return ProjectView{}, fmt.Errorf("%q already has a pull request: %w", it.Title, ErrInvalid)
	}
	if v := Evaluate(p, *it); v.State != StateReady {
		var missing []string
		for _, c := range v.Checks {
			if c.Status != StatusPassed {
				missing = append(missing, c.Name)
			}
		}
		return ProjectView{}, fmt.Errorf("%q has not passed the checks before a pull request yet: %s: %w", it.Title, strings.Join(missing, ", "), ErrInvalid)
	}
	// What is submitted is what GitHub has, and there is nothing to submit
	// until something has been changed: a branch only gets to GitHub with
	// its first commit, which a draft needs too, to have anything to test.
	if p.forge != nil {
		commits, pushed, err := p.forge.Ahead(p.Repo, it.Branch)
		if err != nil {
			return ProjectView{}, err
		}
		if !pushed || commits == 0 {
			return ProjectView{}, fmt.Errorf("%q has no changes to submit yet. Change something and commit it: the sprintless tool pushes the branch %s, and then it can be submitted: %w", it.Title, it.Branch, ErrInvalid)
		}
	}
	// A draft stays a Sprintless thing; anything else becomes a pull request on GitHub.
	if !draft {
		if err := p.number(it); err != nil {
			return ProjectView{}, err
		}
	}
	// Opening it pushes the branch, so the machine has nothing GitHub lacks.
	it.Draft, it.Unsynced = draft, ""
	p.pass(it)
	p.advance()
	return p.view(), nil
}

// Ready marks a draft pull request as ready to be merged.
func (s *Store) Ready(projectID, itemID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	if !it.Draft {
		return ProjectView{}, fmt.Errorf("%q is not a draft: %w", it.Title, ErrInvalid)
	}
	if err := p.number(it); err != nil {
		return ProjectView{}, err
	}
	it.Draft = false
	p.advance()
	return p.view(), nil
}

// Report records the outcome of one requirement for a change, as the runner
// doing the work reports it. Only what the change's gate asks for is taken.
func (s *Store) Report(projectID, itemID, reqID string, res Result) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(it.Gate)
	if g == nil || !slices.ContainsFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID }) {
		return ProjectView{}, fmt.Errorf("%q is not waiting for %q: %w", it.Title, reqID, ErrInvalid)
	}
	if !slices.Contains([]string{StatusPassed, StatusFailed, StatusRunning, StatusWaiting}, res.Status) {
		return ProjectView{}, fmt.Errorf("status %q: %w", res.Status, ErrInvalid)
	}
	if it.Results == nil {
		it.Results = map[string]Result{}
	}
	if len(res.Log) > LogKept {
		res.Log = "…" + strings.ToValidUTF8(res.Log[len(res.Log)-LogKept:], "")
	}
	if res.Again == 0 {
		res.Again = it.Results[reqID].Again
	}
	it.Results[reqID] = res
	if res.Status == StatusPassed || res.Status == StatusFailed {
		p.record(*it, g.Requirements[slices.IndexFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID })], res)
	}
	p.advance()
	return p.view(), nil
}

// Rerun asks for a test to be run again for a change, on the commit it has
// run on already: after a secret was put right, say. What is known of how it
// went is let go, so the runner runs it the next time it looks: the
// sprintless tool on the machine the change is checked out on, the
// Sprintless server, or GitHub, which is asked for a new run.
func (s *Store) Rerun(projectID, itemID, reqID, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	g := p.gate(it.Gate)
	if g == nil {
		return ProjectView{}, fmt.Errorf("%q waits at no gate, so there is no test to run again: %w", it.Title, ErrInvalid)
	}
	at := slices.IndexFunc(g.Requirements, func(r Requirement) bool { return r.ID == reqID && r.Kind == KindSuite })
	if at < 0 {
		return ProjectView{}, fmt.Errorf("%q is not a test %q waits for: %w", reqID, it.Title, ErrInvalid)
	}
	if it.Results[reqID].Status == StatusRunning {
		return ProjectView{}, fmt.Errorf("the test is running already: %w", ErrInvalid)
	}
	if it.Results == nil {
		it.Results = map[string]Result{}
	}
	s.nextID++
	it.Results[reqID] = Result{Status: StatusWaiting, Summary: "Asked to run again", By: by, Again: s.nextID}
	return p.view(), nil
}

// ReleaseMain sends what the main branch holds through the pipeline again,
// from behind the merge, without a change: for an environment that was
// added since, or one that is to get the latest once more. It stops at the
// gates on the way like anything else that was merged.
func (s *Store) ReleaseMain(projectID, by string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	merge := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepAction && st.Merges })
	if merge < 0 || !slices.ContainsFunc(p.Steps[merge+1:], func(st Step) bool { return st.Kind == StepEnvironment }) {
		return ProjectView{}, fmt.Errorf("%s has no environment behind the merge to release to. Add one first: %w", p.Name, ErrInvalid)
	}
	s.nextID++
	head := fmt.Sprintf("%07x", 0xa11ce00+s.nextID)
	if p.forge != nil {
		if head, err = p.forge.Head(p.ID); err != nil {
			return ProjectView{}, err
		}
	}
	if slices.ContainsFunc(p.Items, func(it Item) bool { return it.Branch == "" && it.Commit == head && it.Gate != "" }) {
		return ProjectView{}, fmt.Errorf("%s of the main branch is on its way through the pipeline already: %w", short(head), ErrInvalid)
	}
	it := Item{
		ID: fmt.Sprintf("change-%d", s.nextID), Kind: "release", Title: "Release of main", Ref: short(head), Commit: head, Owner: by,
		About: "What the main branch holds, released as it is, without a change.", Results: map[string]Result{},
	}
	if err := p.actFrom(&it, merge, true); err != nil {
		return ProjectView{}, err
	}
	p.settle(&it, merge)
	p.Items = append(p.Items, it)
	p.advance()
	return p.view(), nil
}

// record keeps a finished run of a test, and lets go of the oldest when
// there are more of that test than are kept.
func (p *Project) record(it Item, r Requirement, res Result) {
	// A test, or a review Sprintless carries out itself.
	if r.Kind != KindSuite && (r.Kind != KindReview || r.Catalog == "") {
		return
	}
	p.NextRun++
	run := Run{ID: p.NextRun, RequirementID: r.ID, Name: r.Name, ItemID: it.ID, Change: it.Title, Ref: it.Ref, Result: res, At: time.Now().UTC()}
	if i := slices.IndexFunc(p.Runners, func(n Runner) bool { return n.ID == r.RunsOn }); i >= 0 {
		run.RunsOn = p.Runners[i].Name
	}
	p.Runs = append(p.Runs, run)
	if n := len(p.runs(r.ID)); n > RunsKept {
		oldest := slices.IndexFunc(p.Runs, func(x Run) bool { return x.RequirementID == r.ID })
		p.Runs = slices.Delete(p.Runs, oldest, oldest+1)
	}
}

func (p *Project) runs(reqID string) []Run {
	var out []Run
	for _, x := range p.Runs {
		if x.RequirementID == reqID {
			out = append(out, x)
		}
	}
	return out
}

// Runs returns the latest runs of a test, newest first, without what they printed.
func (s *Store) Runs(projectID, reqID string) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	out := p.runs(reqID)
	slices.Reverse(out)
	for i := range out {
		out[i].Log = ""
	}
	if out == nil {
		out = []Run{}
	}
	return out, nil
}

// ItemRuns returns the runs that are kept of one change, across all tests,
// newest first, without what they printed.
func (s *Store) ItemRuns(projectID, itemID string) ([]Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	out := []Run{}
	for i := len(p.Runs) - 1; i >= 0; i-- {
		if x := p.Runs[i]; x.ItemID == itemID {
			x.Log = ""
			out = append(out, x)
		}
	}
	return out, nil
}

// Run returns one run of a test, with what it printed.
func (s *Store) Run(projectID string, id int) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return Run{}, err
	}
	for _, x := range p.Runs {
		if x.ID == id {
			return x, nil
		}
	}
	return Run{}, fmt.Errorf("run %d: %w", id, ErrNotFound)
}

// Sync records what a developer's machine has that the branch on GitHub does
// not. An empty text means the machine is clean.
func (s *Store) Sync(projectID, itemID, unsynced string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.save()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	it, err := p.item(itemID)
	if err != nil {
		return ProjectView{}, err
	}
	if it.Kind != "branch" {
		return ProjectView{}, fmt.Errorf("%q is no longer a local change: %w", it.Title, ErrInvalid)
	}
	it.Unsynced = strings.TrimSpace(unsynced)
	return p.view(), nil
}

// DevServer is a project's local server on one developer's machine: what
// `make up` serves while the developer works. The website asks for it to be
// started or stopped; the sprintless tool on the machine does it and says
// how it went.
type DevServer struct {
	// Asked for on the website. Every start counts up Turn, so the tool
	// starts it once per time it is asked, and not again when it stops by
	// itself.
	Wanted bool `json:"wanted"`
	Turn   int  `json:"turn"`
	// What the tool on the machine says.
	Running bool   `json:"running"`
	Problem string `json:"problem,omitempty"` // why it stopped, when it stopped by itself
	Log     string `json:"log,omitempty"`     // the end of what make up printed
	// The problem is that another program is on the port the website wants,
	// and the tool can stop it: the port, and what the program is called.
	Port   int    `json:"port,omitempty"`
	Holder string `json:"holder,omitempty"`
	// The developer asked for what is on this port to be stopped before the
	// local server is started.
	Free int `json:"free,omitempty"`
}

// SetDevServer asks for a project's local server on a machine to be started
// or stopped. Only the machine's owner can.
func (s *Store) SetDevServer(projectID, machine, person string, run bool) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if !s.owns(person, machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of %s's machines: %w", machine, person, ErrInvalid)
	}
	defer s.save()
	if p.DevServers == nil {
		p.DevServers = map[string]DevServer{}
	}
	d := p.DevServers[machine]
	if run && !d.Wanted {
		d.Turn++
		d.Problem, d.Port, d.Holder = "", 0, ""
	}
	d.Wanted, d.Free = run, 0
	// Made-up machines have no tool, so it is as asked right away.
	if s.Demo {
		d.Running = run
	}
	p.DevServers[machine] = d
	return p.view(), nil
}

// FreeDevServerPort asks for the program that is in the way of a project's
// local server on a machine to be stopped, and the local server to be
// started again. Only the machine's owner can, and only when the tool there
// has said that it can stop the program.
func (s *Store) FreeDevServerPort(projectID, machine, person string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if !s.owns(person, machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of %s's machines: %w", machine, person, ErrInvalid)
	}
	d := p.DevServers[machine]
	if d.Port == 0 || d.Wanted || d.Running {
		return ProjectView{}, fmt.Errorf("There is no program in the way of the local server on %s that Sprintless can stop: %w", machine, ErrInvalid)
	}
	defer s.save()
	d.Turn++
	d.Wanted, d.Free = true, d.Port
	d.Problem, d.Port, d.Holder = "", 0, ""
	p.DevServers[machine] = d
	return p.view(), nil
}

// ReportDevServer records what the tool on a machine says about the
// project's local server there. port and holder are for when another
// program is on the port and the tool can stop it.
func (s *Store) ReportDevServer(projectID, machine, person string, running bool, problem, log string, port int, holder string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if !s.owns(person, machine) {
		return ProjectView{}, fmt.Errorf("%q is not one of %s's machines: %w", machine, person, ErrInvalid)
	}
	defer s.save()
	if p.DevServers == nil {
		p.DevServers = map[string]DevServer{}
	}
	d := p.DevServers[machine]
	d.Running, d.Problem = running, problem
	d.Port, d.Holder, d.Free = 0, "", 0
	if !running && problem != "" {
		d.Port, d.Holder = port, holder
	}
	if len(log) > 8000 {
		log = "…" + strings.ToValidUTF8(log[len(log)-8000:], "")
	}
	d.Log = log
	// One that stopped by itself is no longer asked for.
	if !running && problem != "" {
		d.Wanted = false
	}
	p.DevServers[machine] = d
	return p.view(), nil
}

// approvalsLast returns a gate's requirements with its approvals at the end,
// and the rest in the order they were in: a person approves last, when the
// tests and reviews have passed.
func approvalsLast(reqs []Requirement) []Requirement {
	if !slices.ContainsFunc(reqs, func(r Requirement) bool { return r.Kind == KindApproval }) {
		return reqs
	}
	out := slices.Clone(reqs)
	slices.SortStableFunc(out, func(a, b Requirement) int {
		return boolInt(a.Kind == KindApproval) - boolInt(b.Kind == KindApproval)
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// approvalsLast puts the approvals of every gate after its tests and
// reviews, wherever they were put.
func (p *Project) approvalsLast() {
	for i := range p.Steps {
		if p.Steps[i].Kind == StepGate {
			p.Steps[i].Requirements = approvalsLast(p.Steps[i].Requirements)
		}
	}
}
