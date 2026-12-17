package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The kinds of environment that can be added to a pipeline.
const (
	// EnvBranch is an environment that is deployed from a branch: whatever
	// hosts it, such as Netlify or Vercel, publishes what the branch holds.
	// Releasing to it is moving the branch.
	EnvBranch = "branch"
	// EnvNetlifySubsite is a site of its own on Netlify that is served under
	// a path of another site there, such as /podcast. It is deployed from a
	// branch like the other kind; Sprintless makes its site on Netlify and
	// has the other site hand the path to it.
	EnvNetlifySubsite = "netlify-subsite"
	// EnvNetlifySite is a site of its own on Netlify, at an address of its
	// own under a domain whose DNS is on Netlify, such as shop.example.com.
	// It is deployed from a branch; Sprintless makes the site on Netlify and
	// points the address at it. Other environments can be subsites of it.
	EnvNetlifySite = "netlify-site"
)

// Environment is what someone fills in to add an environment to a pipeline.
type Environment struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Branch string `json:"branch"` // the branch it is deployed from
	URL    string `json:"url"`    // where it can be seen, if anywhere
	// A subsite on Netlify: the account an administrator added, the site
	// there it is served under a path of, and the path.
	Netlify string `json:"netlify"`
	Site    string `json:"site"`
	Path    string `json:"path"`
	// A site of its own on Netlify: the account, the domain there its
	// address is under, and the first part of the address.
	Domain    string `json:"domain"`
	Subdomain string `json:"subdomain"`
	// Or a site that is on Netlify already, built from the project's
	// repository: it is taken as it is, in place of a new one.
	Existing string `json:"existing"`
	// Who adds it. A change Sprintless starts for it is theirs.
	By string `json:"-"`
	// The approvals a change needs before it is released to it.
	Approvals []Approval `json:"approvals"`
}

// Approval is an approval by anyone with a role, or by one person.
type Approval struct {
	Name string `json:"name"`
	Role string `json:"role"`
	User string `json:"user"`
}

// A branch's name, kept to what is the same on every host and in an address.
var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// AddEnvironment puts an environment at the end of a pipeline, behind a gate
// of its own and the action that releases to it. For one deployed from a
// branch, the branch is made on GitHub from the main branch if it is not
// there already. For a subsite on Netlify, its site is made there too, and
// the site that hosts it is told to hand it its path.
func (s *Store) AddEnvironment(projectID string, e Environment) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if e.Kind != EnvBranch && e.Kind != EnvNetlifySubsite && e.Kind != EnvNetlifySite {
		return ProjectView{}, fmt.Errorf("environment kind %q: %w", e.Kind, ErrInvalid)
	}
	name := strings.TrimSpace(e.Name)
	id := strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id == "" {
		return ProjectView{}, fmt.Errorf("An environment needs a name: %w", ErrInvalid)
	}
	gateID, actionID := "to-"+id, "release-"+id
	branch := strings.TrimSpace(e.Branch)
	if !branchName.MatchString(branch) || strings.Contains(branch, "..") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") {
		return ProjectView{}, fmt.Errorf("A branch is named with letters, digits, dots, hyphens and underscores, such as release: %w", ErrInvalid)
	}
	for _, st := range p.Steps {
		switch {
		case st.ID == id, st.ID == gateID, st.ID == actionID, st.Kind == StepEnvironment && strings.EqualFold(st.Name, name):
			return ProjectView{}, fmt.Errorf("There is already something called %s in this pipeline: %w", name, ErrInvalid)
		case st.Kind == StepEnvironment && st.Branch == branch:
			return ProjectView{}, fmt.Errorf("%s is already deployed from the branch %s: %w", st.Name, branch, ErrInvalid)
		}
	}
	if slices.ContainsFunc(p.Items, func(it Item) bool { return it.Branch == branch }) {
		return ProjectView{}, fmt.Errorf("The branch %s belongs to a change that is being worked on: %w", branch, ErrInvalid)
	}
	gate := Step{ID: gateID, Kind: StepGate, Name: "Before release to " + name}
	// An approval is given in Sprintless; moving a branch happens on GitHub.
	approveOn, releaseOn := "", ""
	for _, r := range p.Runners {
		if r.Developer {
			continue
		}
		if approveOn == "" || r.ID == RunnerSprintless {
			approveOn = r.ID
		}
		if releaseOn == "" || r.ID == RunnerGitHub {
			releaseOn = r.ID
		}
	}
	if releaseOn == "" {
		return ProjectView{}, fmt.Errorf("This pipeline has no runner that can release: %w", ErrInvalid)
	}
	next := s.nextID
	for _, a := range e.Approvals {
		r := Requirement{Kind: KindApproval, Name: strings.TrimSpace(a.Name), RunsOn: approveOn}
		if r.Name == "" {
			r.Name = "Approval"
		}
		if r.Role, r.User, err = s.approval(p, a.Role, a.User); err != nil {
			return ProjectView{}, err
		}
		next++
		r.ID = fmt.Sprintf("new-%d", next)
		gate.Requirements = append(gate.Requirements, r)
	}
	env := Step{ID: id, Kind: StepEnvironment, Name: name, URL: strings.TrimSpace(e.URL), Branch: branch}
	var account Netlify
	var host HostSite
	if e.Kind == EnvNetlifySubsite {
		// Typed without its slash, it is the same path.
		e.Path = "/" + strings.TrimPrefix(strings.TrimSpace(e.Path), "/")
		if account, host, err = s.planSubsite(p, e); err != nil {
			return ProjectView{}, err
		}
	}
	var domain HostDomain
	var address string
	var existing HostSite
	if e.Kind == EnvNetlifySite && e.Existing != "" {
		if account, existing, err = s.planExisting(p, e, branch); err != nil {
			return ProjectView{}, err
		}
	} else if e.Kind == EnvNetlifySite {
		if account, domain, address, err = s.planSite(p, e); err != nil {
			return ProjectView{}, err
		}
	}
	if p.forge != nil {
		// Everything is checked by now, so nothing is made on GitHub in vain.
		head, err := p.forge.EnsureBranch(p.ID, branch)
		if err != nil {
			return ProjectView{}, err
		}
		env.Version = short(head)
	}
	if e.Kind == EnvNetlifySubsite {
		site, err := s.Hosting.CreateSubsite(account.Token, host, subsiteName(host, e.Path), p.Repo, branch, e.Path)
		if err != nil {
			return ProjectView{}, err
		}
		env.URL = strings.TrimPrefix(strings.TrimPrefix(host.URL, "https://"), "http://") + e.Path
		env.Subsite = &Subsite{Netlify: account.ID, Host: host.ID, HostName: host.Name, Path: e.Path, Site: site.ID, Target: site.URL}
		// The path is handed over last, when there is a site to hand it to.
		routes := s.routes(host.ID)
		routes[e.Path] = site.URL
		if err := s.Hosting.SetRoutes(account.Token, host.ID, routes); err != nil {
			return ProjectView{}, err
		}
	}
	if e.Kind == EnvNetlifySite && e.Existing != "" {
		// Releasing to it is moving the branch, so that is the branch the
		// site is deployed from. It was just made from the main branch when
		// it was not there, so the site holds what it held.
		if existing.Branch != branch {
			if err := s.Hosting.SetBranch(account.Token, existing.ID, branch); err != nil {
				return ProjectView{}, err
			}
		}
		env.URL = strings.TrimPrefix(strings.TrimPrefix(existing.URL, "https://"), "http://")
		env.Site = &HostedSite{Netlify: account.ID, Site: existing.ID, Name: existing.Name, Address: env.URL}
	} else if e.Kind == EnvNetlifySite {
		// The site is called what its address is, which nobody else has.
		site, err := s.Hosting.CreateSite(account.Token, domain, strings.ReplaceAll(address, ".", "-"), address, p.Repo, branch)
		if err != nil {
			return ProjectView{}, err
		}
		env.URL = address
		env.Site = &HostedSite{Netlify: account.ID, Site: site.ID, Name: site.Name, Address: address}
	}
	s.nextID = next
	p.Steps = append(slices.Clone(p.Steps), gate,
		Step{ID: actionID, Kind: StepAction, Name: "Release to " + name, RunsOn: releaseOn, Fixed: true, To: id, Branch: branch, Detail: "Branch " + branch},
		env,
	)
	if e.Kind == EnvNetlifySite {
		s.hostSubsites(p, e.By)
	}
	s.save()
	return p.view(), nil
}

// UpdateEnvironment changes what can be changed about an environment that
// was added to a pipeline: what it is called, and where it can be seen when
// that is not something Netlify decides. Its kind, its branch and what it is
// on Netlify stay; for another of those, a new environment is added.
func (s *Store) UpdateEnvironment(projectID, envID string, e Environment) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	at := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepEnvironment && st.ID == envID })
	if at < 0 {
		return ProjectView{}, fmt.Errorf("environment %q: %w", envID, ErrNotFound)
	}
	if p.Steps[at].Branch == "" || at < 2 || p.Steps[at-1].Kind != StepAction || p.Steps[at-1].To != envID || p.Steps[at-2].Kind != StepGate {
		return ProjectView{}, fmt.Errorf("%s is part of the pipeline every project has, and cannot be changed: %w", p.Steps[at].Name, ErrInvalid)
	}
	name := strings.TrimSpace(e.Name)
	if name == "" {
		return ProjectView{}, fmt.Errorf("An environment needs a name: %w", ErrInvalid)
	}
	for i, st := range p.Steps {
		if i != at && st.Kind == StepEnvironment && strings.EqualFold(st.Name, name) {
			return ProjectView{}, fmt.Errorf("There is already an environment called %s in this pipeline: %w", name, ErrInvalid)
		}
	}
	defer s.save()
	p.Steps = slices.Clone(p.Steps)
	env, action, gate := &p.Steps[at], &p.Steps[at-1], &p.Steps[at-2]
	// The gate and the release are named after it, unless someone renamed them.
	if gate.Name == "Before release to "+env.Name {
		gate.Name = "Before release to " + name
	}
	if action.Name == "Release to "+env.Name {
		action.Name = "Release to " + name
	}
	env.Name = name
	if env.Subsite == nil && env.Site == nil {
		env.URL = strings.TrimSpace(e.URL)
	}
	return p.view(), nil
}

// RemoveEnvironment takes an environment that was added to a pipeline out of
// it again, with its gate and its action. What the gate asked for is kept,
// in no gate, and what waited at it goes on. The branch on GitHub is left as
// it is. A subsite's path is taken back by the site that hosted it; its own
// site on Netlify is left as it is, and so is a site of its own there.
func (s *Store) RemoveEnvironment(projectID, envID string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	at := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepEnvironment && st.ID == envID })
	if at < 0 {
		return ProjectView{}, fmt.Errorf("environment %q: %w", envID, ErrNotFound)
	}
	// Only one that was added here: a gate, its action and the environment.
	if p.Steps[at].Branch == "" || at < 2 || p.Steps[at-1].Kind != StepAction || p.Steps[at-1].To != envID || p.Steps[at-2].Kind != StepGate {
		return ProjectView{}, fmt.Errorf("%s is part of the pipeline every project has, and cannot be removed: %w", p.Steps[at].Name, ErrInvalid)
	}
	if sub := p.Steps[at].Subsite; sub != nil {
		account, err := s.netlifyAccount(sub.Netlify)
		if err != nil {
			return ProjectView{}, err
		}
		routes := s.routes(sub.Host)
		delete(routes, sub.Path)
		if err := s.Hosting.SetRoutes(account.Token, sub.Host, routes); err != nil {
			return ProjectView{}, err
		}
	}
	defer s.save()
	gate := p.Steps[at-2]
	for _, r := range gate.Requirements {
		r.RunsOn = ""
		p.Unassigned = append(p.Unassigned, r)
	}
	p.Steps = slices.Delete(slices.Clone(p.Steps), at-2, at+1)
	s.forgetSecrets(p, envID)
	p.Releases = slices.DeleteFunc(p.Releases, func(r Release) bool { return r.Environment == envID })
	// What waited at the gate waits at the one that came after, or is through.
	after := ""
	for _, st := range p.Steps[at-2:] {
		if st.Kind == StepGate {
			after = st.ID
			break
		}
	}
	for i := range p.Items {
		if it := &p.Items[i]; it.Gate == gate.ID {
			it.Gate, it.Problem, it.Results = after, "", map[string]Result{}
		}
	}
	p.advance()
	return p.view(), nil
}

// Branches is what an environment can be deployed from: a repository's
// branches, without the main branch, and which environment each one is
// deployed to already, if any.
type Branches struct {
	Main     string   `json:"main"`
	Branches []string `json:"branches"`
	// Per branch: the environment that is deployed from it, or the change
	// that is worked on in it. Those cannot be picked.
	Taken map[string]string `json:"taken"`
}

// Branches returns the branches an environment of a project can be deployed
// from.
func (s *Store) Branches(projectID string) (Branches, error) {
	s.mu.Lock()
	p, err := s.project(projectID)
	if err != nil {
		s.mu.Unlock()
		return Branches{}, err
	}
	forge, id := p.forge, p.ID
	out := Branches{Main: "main", Branches: []string{}, Taken: map[string]string{}}
	for _, st := range p.Steps {
		if st.Kind == StepEnvironment && st.Branch != "" {
			out.Taken[st.Branch] = st.Name
		}
	}
	for _, it := range p.Items {
		if it.Branch != "" && it.Kind == "branch" {
			out.Taken[it.Branch] = "the change " + it.Title
		}
	}
	names := slices.Clone(p.demoBranches)
	if forge == nil {
		for b := range out.Taken {
			names = append(names, b)
		}
	}
	s.mu.Unlock()
	// GitHub is asked without holding the lock.
	if forge != nil {
		if names, out.Main, err = forge.Branches(id); err != nil {
			return Branches{}, err
		}
	}
	for _, b := range names {
		if b != out.Main && !slices.Contains(out.Branches, b) {
			out.Branches = append(out.Branches, b)
		}
	}
	slices.Sort(out.Branches)
	return out, nil
}

// CreateBranch makes a new branch in a project's repository from its main
// branch, for an environment to be deployed from.
func (s *Store) CreateBranch(projectID, branch string) (Branches, error) {
	branch = strings.TrimSpace(branch)
	if !branchName.MatchString(branch) || strings.Contains(branch, "..") || strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") {
		return Branches{}, fmt.Errorf("A branch is named with letters, digits, dots, hyphens and underscores, such as release: %w", ErrInvalid)
	}
	have, err := s.Branches(projectID)
	if err != nil {
		return Branches{}, err
	}
	if branch == have.Main || slices.Contains(have.Branches, branch) {
		return Branches{}, fmt.Errorf("There is a branch called %s already: %w", branch, ErrInvalid)
	}
	s.mu.Lock()
	p, err := s.project(projectID)
	if err != nil {
		s.mu.Unlock()
		return Branches{}, err
	}
	forge, id := p.forge, p.ID
	if forge == nil {
		p.demoBranches = append(p.demoBranches, branch)
	}
	s.mu.Unlock()
	if forge != nil {
		if _, err := forge.EnsureBranch(id, branch); err != nil {
			return Branches{}, err
		}
	}
	return s.Branches(projectID)
}
