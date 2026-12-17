package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Hosting is Netlify, when an administrator has added an account there.
type Hosting interface {
	// Sites returns every site a token can see, each with whether it is ready
	// to host subsites.
	Sites(token string) ([]HostSite, error)
	// Site returns one site, with whether it is ready to host subsites.
	Site(token, id string) (HostSite, error)
	// Answers reports whether there is a page at an address already.
	Answers(address string) (bool, error)
	// CreateSubsite makes the site a subsite is deployed to, beside the site
	// that hosts it: built from a branch of a repository, and told the path
	// it is served under. Asked again, it returns the site it made.
	CreateSubsite(token string, host HostSite, name, repo, branch, path string) (HostSite, error)
	// SetRoutes tells a host site which paths it hands to which subsite: each
	// path with the address the subsite is at. It replaces what was there.
	SetRoutes(token, siteID string, routes map[string]string) error
	// Domains returns the domains whose DNS is on Netlify, each with the
	// names under it that are in use already.
	Domains(token string) ([]HostDomain, error)
	// CreateSite makes a site of its own at an address under such a domain:
	// built from a branch of a repository, with the address pointed at it.
	// Asked again, it returns the site it made.
	CreateSite(token string, domain HostDomain, name, address, repo, branch string) (HostSite, error)
	// Deploy returns what the host says about its deploy of a commit to a
	// site: whether there is one yet, and how far it has got.
	Deploy(token, siteID, commit string) (HostDeploy, error)
	// SetBranch has a site deployed from another branch of its repository.
	SetBranch(token, siteID, branch string) error
	// SetAccess changes who can see a site: from what it was to everyone,
	// to the people in the account only, or to nobody.
	SetAccess(token, siteID, from, to string) error
	// HostFile returns the file a site's repository needs for the site to
	// host subsites, and where it goes in the repository.
	HostFile() (path string, data []byte)
}

// Who can see an environment that is a site on Netlify.
const (
	// AccessPublic: everyone, as a site is when it is made.
	AccessPublic = ""
	// AccessPrivate: the people in the account on Netlify and the ones
	// invited to the site there. Netlify asks a visitor to log in.
	AccessPrivate = "private"
	// AccessOffline: nobody. The site is disabled on Netlify, with what it
	// is set up with kept, and a subsite's path is taken back by its host.
	AccessOffline = "offline"
)

// SetAccess changes who can see an environment that is a site or a subsite
// on Netlify. Nothing in the pipeline changes with it: changes are released
// to a site that is private as to any other.
func (s *Store) SetAccess(projectID, envID, access string) (ProjectView, error) {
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
	if access != AccessPublic && access != AccessPrivate && access != AccessOffline {
		return ProjectView{}, fmt.Errorf("An environment is public, private or offline, not %q: %w", access, ErrInvalid)
	}
	env := p.Steps[at]
	account, site := "", ""
	switch {
	case env.Subsite != nil:
		account, site = env.Subsite.Netlify, env.Subsite.Site
	case env.Site != nil:
		account, site = env.Site.Netlify, env.Site.Site
	default:
		return ProjectView{}, fmt.Errorf("%s is not a site Sprintless made on Netlify, so who can see it is set where it is hosted: %w", env.Name, ErrInvalid)
	}
	if env.Access == access {
		return p.view(), nil
	}
	n, err := s.netlifyAccount(account)
	if err != nil {
		return ProjectView{}, err
	}
	if err := s.Hosting.SetAccess(n.Token, site, env.Access, access); err != nil {
		return ProjectView{}, err
	}
	was := env.Access
	p.Steps = slices.Clone(p.Steps)
	p.Steps[at].Access = access
	s.save()
	// A subsite that is offline has no path at its host, so the host
	// answers there as if the subsite had never been.
	if sub := env.Subsite; sub != nil && (was == AccessOffline || access == AccessOffline) {
		if err := s.Hosting.SetRoutes(n.Token, sub.Host, s.routes(sub.Host)); err != nil {
			return ProjectView{}, fmt.Errorf("%s is %s on Netlify now, but %s could not be told about %s: %w", env.Name, accessName(access), sub.HostName, sub.Path, err)
		}
	}
	return p.view(), nil
}

func accessName(access string) string {
	if access == AccessPublic {
		return "public"
	}
	return access
}

// HostDomain is a domain whose DNS is on Netlify, such as example.com. A
// site can be given an address under it.
type HostDomain struct {
	ID          string   `json:"-"`
	Name        string   `json:"name"`
	AccountSlug string   `json:"-"`
	Taken       []string `json:"taken"` // the names under it that are in use, in full
}

// HostedSite is what an environment that is a site of its own on Netlify
// remembers.
type HostedSite struct {
	Netlify string `json:"netlify"` // the account, as an administrator added it
	Site    string `json:"site"`    // the site on Netlify
	Name    string `json:"name"`    // what that site is called there
	Address string `json:"address"` // its address, such as shop.example.com
}

// What a site's address has before its domain: shop in shop.example.com,
// or several names with dots between, as test1.staging in
// test1.staging.example.com.
var subdomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// HostSite is a site on Netlify.
type HostSite struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Ready bool   `json:"ready"` // it can host subsites
	// It is the site of an environment here, so it will be able to host
	// subsites once it is deployed.
	Ours bool `json:"ours,omitempty"`
	// It is not ready, but Sprintless can make it so: its code is in the
	// organization on GitHub, in the repository Source. Otherwise Why says
	// what keeps Sprintless from it.
	Enable bool   `json:"enable,omitempty"`
	Source string `json:"source,omitempty"`
	Why    string `json:"why,omitempty"`
	// The file it needs is in its repository; Netlify has yet to deploy it.
	Deploying bool `json:"deploying,omitempty"`
	// The account it is in, the repository it is built from and the
	// connection to GitHub it is built through. A subsite is made with the same.
	Account      string `json:"-"`
	AccountSlug  string `json:"-"`
	Repo         string `json:"-"`
	Installation int    `json:"-"`
	// Where Netlify gets the code: github, the branch it deploys, and the
	// folder of the repository the site is in, when it is not all of it.
	Provider string `json:"-"`
	Branch   string `json:"-"`
	Base     string `json:"-"`
}

// Netlify is an account on Netlify that an administrator has added, with the
// token Sprintless acts there with.
type Netlify struct {
	ID    string
	Name  string
	Token string
	// The domains a site of its own may get an address under. An account
	// often has more domains than people should make addresses under, so
	// only the ones an administrator has switched on are offered, unless
	// all of them are.
	Domains    []string `json:",omitempty"`
	AllDomains bool     `json:",omitempty"`
}

// NetlifyView is an account on Netlify without its token.
type NetlifyView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Ending string `json:"ending,omitempty"` // how the token ends, for telling them apart
	// The domains a site of its own may get an address under.
	Domains    []string `json:"domains"`
	AllDomains bool     `json:"allDomains"`
}

// Subsite is what an environment that is a subsite on Netlify remembers.
type Subsite struct {
	Netlify  string `json:"netlify"`  // the account, as an administrator added it
	Host     string `json:"host"`     // the site it is served under a path of
	HostName string `json:"hostName"` // what that site is called
	Path     string `json:"path"`     // the path, such as /podcast
	Site     string `json:"site"`     // the site it is deployed to itself
	Target   string `json:"target"`   // that site's own address
}

// A subsite's path is one part of an address, in small letters.
var subsitePath = regexp.MustCompile(`^/[a-z0-9][a-z0-9-]{0,39}$`)

// NetlifyAccounts returns the accounts on Netlify an administrator has added.
func (s *Store) NetlifyAccounts() []NetlifyView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := []NetlifyView{}
	for _, n := range s.netlify {
		v := NetlifyView{ID: n.ID, Name: n.Name, Domains: append([]string{}, n.Domains...), AllDomains: n.AllDomains}
		if len(n.Token) > 8 {
			v.Ending = n.Token[len(n.Token)-4:]
		}
		views = append(views, v)
	}
	return views
}

// AddNetlify is an administrator adding an account on Netlify. The token is
// tried first, so one that does not work is never kept.
func (s *Store) AddNetlify(name, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, token = strings.TrimSpace(name), strings.TrimSpace(token)
	id := strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	switch {
	case s.Hosting == nil:
		return fmt.Errorf("This server has made-up projects, and they are not hosted anywhere: %w", ErrInvalid)
	case id == "":
		return fmt.Errorf("The account needs a name: %w", ErrInvalid)
	case token == "":
		return fmt.Errorf("The account needs a token. Make one on Netlify under User settings, Applications, Personal access tokens: %w", ErrInvalid)
	case slices.ContainsFunc(s.netlify, func(n Netlify) bool { return n.ID == id }):
		return fmt.Errorf("There is already an account called %s: %w", name, ErrInvalid)
	}
	if _, err := s.Hosting.Sites(token); err != nil {
		return err
	}
	s.netlify = append(s.netlify, Netlify{ID: id, Name: name, Token: token})
	s.save()
	return nil
}

// RemoveNetlify takes an account on Netlify away again. One that a subsite
// is on stays, since the subsite could not be taken out without it.
func (s *Store) RemoveNetlify(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.netlify, func(n Netlify) bool { return n.ID == id })
	if at < 0 {
		return fmt.Errorf("Netlify account %q: %w", id, ErrNotFound)
	}
	for _, p := range s.projects {
		for _, st := range p.Steps {
			if st.Subsite != nil && st.Subsite.Netlify == id {
				return fmt.Errorf("%s in %s is a subsite on %s. Take it out of the pipeline first: %w", st.Name, p.Name, s.netlify[at].Name, ErrInvalid)
			}
			if st.Site != nil && st.Site.Netlify == id {
				return fmt.Errorf("%s in %s is a site on %s. Take it out of the pipeline first: %w", st.Name, p.Name, s.netlify[at].Name, ErrInvalid)
			}
		}
	}
	s.netlify = slices.Delete(s.netlify, at, at+1)
	s.save()
	return nil
}

// HostSites returns the sites in an account on Netlify, with whether each is
// ready to host subsites.
func (s *Store) HostSites(id string) ([]HostSite, error) {
	s.mu.Lock()
	n, err := s.netlifyAccount(id)
	hosting := s.Hosting
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sites, err := hosting.Sites(n.Token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range sites {
		s.judge(&sites[i])
	}
	return sites, nil
}

// judge says of a site whether it is the site of an environment here and,
// when it cannot host subsites yet, whether Sprintless can make it ready.
// The caller holds the lock.
func (s *Store) judge(site *HostSite) {
	site.Ours = s.ours(site.ID)
	if site.Ready || site.Ours {
		return
	}
	if _, why := s.sourceOf(*site); why != "" {
		site.Why = why
		return
	}
	site.Enable, site.Source = true, site.Repo
}

// sourceOf returns the repository in the organization a site on Netlify is
// built from, or why Sprintless cannot change what the site is built from.
func (s *Store) sourceOf(site HostSite) (name, why string) {
	if s.Forge == nil {
		return "", "Sprintless has no organization on GitHub here"
	}
	org := s.Forge.Organization()
	owner, name, ok := strings.Cut(site.Repo, "/")
	switch {
	case site.Repo == "":
		return "", "it is not built from a repository"
	case site.Provider != "" && site.Provider != "github":
		return "", "its code is not on GitHub"
	case !ok || !strings.EqualFold(owner, org):
		return "", "its code is not in " + org + " on GitHub"
	}
	return name, ""
}

// HostSite returns one site in an account on Netlify as it is right now.
func (s *Store) HostSite(account, siteID string) (HostSite, error) {
	s.mu.Lock()
	n, err := s.netlifyAccount(account)
	hosting := s.Hosting
	s.mu.Unlock()
	if err != nil {
		return HostSite{}, err
	}
	site, err := hosting.Site(n.Token, siteID)
	if err != nil {
		return HostSite{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.judge(&site)
	return site, nil
}

// MakeHost makes a site on Netlify ready to host subsites, when it is suited
// for it: built from the main branch of a repository in the organization.
// The file the site needs is committed there, and Netlify deploys the site
// with it by itself. The site is returned as deploying; it is ready when
// Netlify is done.
func (s *Store) MakeHost(account, siteID string) (HostSite, error) {
	site, err := s.HostSite(account, siteID)
	if err != nil || site.Ready {
		return site, err
	}
	if site.Ours {
		return site, fmt.Errorf("%s is the site of an environment here. It hosts subsites once a change is released to it: %w", site.Name, ErrInvalid)
	}
	if !site.Enable {
		return site, fmt.Errorf("Sprintless cannot make %s ready for subsites: %s: %w", site.Name, site.Why, ErrInvalid)
	}
	s.mu.Lock()
	forge, hosting := s.Forge, s.Hosting
	name, _ := s.sourceOf(site)
	s.mu.Unlock()
	_, main, err := forge.Branches(name)
	if err != nil {
		return site, fmt.Errorf("Sprintless cannot read %s on GitHub, which %s is built from: %w", site.Repo, site.Name, err)
	}
	// Only the main branch is committed to, and Netlify only deploys the
	// branch the site is set to.
	if site.Branch != "" && site.Branch != main {
		return site, fmt.Errorf("%s is deployed from the branch %s of %s, not from its main branch %s, so Sprintless leaves it alone. Put the edge function in that branch by hand: %w", site.Name, site.Branch, site.Repo, main, ErrInvalid)
	}
	head, err := forge.Head(name)
	if err != nil {
		return site, err
	}
	tree, err := forge.Tree(name, head)
	if err != nil {
		return site, err
	}
	path, data := hosting.HostFile()
	if base := strings.Trim(site.Base, "/"); base != "" {
		path = base + "/" + path
	}
	site.Deploying = true
	// It is there already: the site only has to be deployed with it.
	if _, there := tree[path]; there {
		return site, nil
	}
	message := "Let the site host subsites\n\nAdds the edge function from Sprintless, so that environments can be subsites of " + site.Name + " on Netlify. Nothing else changes: until a subsite is added, the site answers as it did."
	if err := forge.Commit(name, head, message, []FileChange{{Path: path, Mode: "100644", Data: data}}); err != nil {
		return site, fmt.Errorf("the edge function could not be committed to %s of %s: %w", main, site.Repo, err)
	}
	return site, nil
}

// ours reports whether a site on Netlify is the site of an environment here.
func (s *Store) ours(siteID string) bool {
	for _, p := range s.projects {
		for _, st := range p.Steps {
			if st.Site != nil && st.Site.Site == siteID {
				return true
			}
		}
	}
	return false
}

// hostSubsites sees to it that a site of its own can host subsites: its
// repository needs a file for that, and when the file is not there, a change
// that adds it is started, waiting at the local checks like any other. The
// site hosts subsites once that change is released to it. Not being able to
// is no reason to refuse the site; the file can be added by hand too.
func (s *Store) hostSubsites(p *Project, owner string) {
	path, data := s.Hosting.HostFile()
	const branch = "host-subsites"
	local := slices.IndexFunc(p.Steps, func(st Step) bool { return st.Kind == StepGate && st.Local })
	if path == "" || local < 0 || slices.ContainsFunc(p.Items, func(it Item) bool { return it.Ref == branch }) {
		return
	}
	head, err := p.forge.Head(p.ID)
	if err != nil {
		return
	}
	tree, err := p.forge.Tree(p.ID, head)
	if err != nil {
		return
	}
	if _, there := tree[path]; there {
		return
	}
	about := "Adds the edge function from Sprintless, so that other environments can be subsites of this site on Netlify. Nothing else changes: until a subsite is added, the site answers as it did."
	if err := p.forge.CommitBranch(p.ID, branch, head, "Let the site host subsites\n\n"+about, []FileChange{{Path: path, Mode: "100644", Data: data}}); err != nil {
		return
	}
	s.nextID++
	p.Items = append(p.Items, Item{
		ID: fmt.Sprintf("change-%d", s.nextID), Kind: "branch", Title: "Host subsites", Ref: branch, Branch: branch,
		Owner: owner, About: about, Gate: p.Steps[local].ID, Results: map[string]Result{},
	})
	p.advance()
}

// NetlifyDomain is a domain in an account on Netlify, with whether sites of
// their own may get an address under it.
type NetlifyDomain struct {
	Name    string `json:"name"`
	Allowed bool   `json:"allowed"`
}

// allows reports whether a site of its own may get an address under a domain.
func (n Netlify) allows(domain string) bool {
	return n.AllDomains || slices.Contains(n.Domains, domain)
}

// NetlifyDomains returns every domain whose DNS is on Netlify in an account,
// for an administrator to pick among.
func (s *Store) NetlifyDomains(id string) ([]NetlifyDomain, error) {
	s.mu.Lock()
	n, err := s.netlifyAccount(id)
	hosting := s.Hosting
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	found, err := hosting.Domains(n.Token)
	if err != nil {
		return nil, err
	}
	domains := []NetlifyDomain{}
	for _, d := range found {
		domains = append(domains, NetlifyDomain{Name: d.Name, Allowed: n.allows(d.Name)})
	}
	slices.SortFunc(domains, func(a, b NetlifyDomain) int { return strings.Compare(a.Name, b.Name) })
	return domains, nil
}

// SetNetlifyDomain is an administrator saying whether sites of their own
// may get addresses under a domain in an account on Netlify. The domain has
// to have its DNS there, since that is where the addresses are made. The
// sites that have an address under one that is switched off keep it; no new
// ones can be made there.
func (s *Store) SetNetlifyDomain(id, domain string, allowed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.netlify, func(n Netlify) bool { return n.ID == id })
	if at < 0 || s.Hosting == nil {
		return fmt.Errorf("Netlify account %q: %w", id, ErrNotFound)
	}
	n := &s.netlify[at]
	domain = strings.Trim(strings.ToLower(strings.TrimSpace(domain)), ".")
	i := slices.Index(n.Domains, domain)
	if !allowed {
		if i >= 0 {
			n.Domains = slices.Delete(n.Domains, i, i+1)
			s.save()
		}
		return nil
	}
	if i >= 0 {
		return nil
	}
	found, err := s.Hosting.Domains(n.Token)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(found, func(d HostDomain) bool { return d.Name == domain }) {
		return fmt.Errorf("%s is not a domain whose DNS is on Netlify in %s: %w", domain, n.Name, ErrInvalid)
	}
	n.Domains = append(n.Domains, domain)
	slices.Sort(n.Domains)
	s.save()
	return nil
}

// SetNetlifyAllDomains is an administrator saying that sites may get
// addresses under every domain in an account, also the ones that come
// later. Switched off, the domains that were picked one by one count again.
func (s *Store) SetNetlifyAllDomains(id string, all bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.netlify, func(n Netlify) bool { return n.ID == id })
	if at < 0 {
		return fmt.Errorf("Netlify account %q: %w", id, ErrNotFound)
	}
	s.netlify[at].AllDomains = all
	s.save()
	return nil
}

// HostDomains returns the domains in an account on Netlify that a site can
// be given an address under: the ones an administrator has switched on, as
// long as their DNS is still there.
func (s *Store) HostDomains(id string) ([]HostDomain, error) {
	s.mu.Lock()
	n, err := s.netlifyAccount(id)
	hosting := s.Hosting
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !n.AllDomains && len(n.Domains) == 0 {
		return []HostDomain{}, nil
	}
	found, err := hosting.Domains(n.Token)
	if err != nil {
		return nil, err
	}
	allowed := []HostDomain{}
	for _, d := range found {
		if n.allows(d.Name) {
			allowed = append(allowed, d)
		}
	}
	return allowed, nil
}

// planSite checks that an environment can become a site of its own on
// Netlify, before anything is made anywhere: the account is there, the
// address is under a domain an administrator has switched on, whose DNS is on
// Netlify, and it is free. It returns the account, the domain and the address in full.
func (s *Store) planSite(p *Project, e Environment) (Netlify, HostDomain, string, error) {
	fail := func(err error) (Netlify, HostDomain, string, error) { return Netlify{}, HostDomain{}, "", err }
	if p.forge == nil {
		return fail(fmt.Errorf("A site on Netlify is built from a repository on GitHub, and this project is made up: %w", ErrInvalid))
	}
	n, err := s.netlifyAccount(e.Netlify)
	if err != nil {
		return fail(fmt.Errorf("A site on Netlify needs an account there. An administrator adds one on the administration page: %w", ErrInvalid))
	}
	name := strings.ToLower(strings.TrimSpace(e.Subdomain))
	if !subdomain.MatchString(name) {
		return fail(fmt.Errorf("The first part of the address is in small letters, digits and hyphens, such as shop, or several of those with dots between, such as test1.staging: %w", ErrInvalid))
	}
	// The site on Netlify is called what its address is, and a name there
	// has room for 63 letters.
	if len(name)+1+len(e.Domain) > 63 {
		return fail(fmt.Errorf("%s.%s is too long for Netlify, which takes 63 letters. Pick a shorter name: %w", name, e.Domain, ErrInvalid))
	}
	if !n.allows(e.Domain) {
		return fail(fmt.Errorf("%s is not a domain that sites can get an address under. An administrator switches it on on the administration page: %w", e.Domain, ErrInvalid))
	}
	domains, err := s.Hosting.Domains(n.Token)
	if err != nil {
		return fail(err)
	}
	at := slices.IndexFunc(domains, func(d HostDomain) bool { return d.Name == e.Domain })
	if at < 0 {
		return fail(fmt.Errorf("%s is not a domain whose DNS is on Netlify in this account: %w", e.Domain, ErrInvalid))
	}
	address := name + "." + domains[at].Name
	for _, other := range s.projects {
		for _, st := range other.Steps {
			if st.Site != nil && st.Site.Address == address {
				return fail(fmt.Errorf("%s is the address of %s in %s already: %w", address, st.Name, other.Name, ErrInvalid))
			}
		}
	}
	if slices.Contains(domains[at].Taken, address) {
		return fail(fmt.Errorf("%s is in use already. Pick another name, or remove its DNS record on Netlify first: %w", address, ErrInvalid))
	}
	if err := builds(p); err != nil {
		return fail(err)
	}
	return n, domains[at], address, nil
}

// ExistingSite is a site that is on Netlify already and is built from a
// project's repository, so it can be taken as an environment of the project.
type ExistingSite struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Branch string `json:"branch"` // the branch it is deployed from now
	// It is deployed from the main branch, which every merged change is on:
	// as an environment it is deployed from a branch of its own.
	Main bool `json:"main"`
}

// ExistingSites returns the sites in an account on Netlify that are built
// from a project's repository and are no environment here yet.
func (s *Store) ExistingSites(projectID, account string) ([]ExistingSite, error) {
	s.mu.Lock()
	p, err := s.project(projectID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	n, err := s.netlifyAccount(account)
	hosting, forge, id, repo := s.Hosting, p.forge, p.ID, p.Repo
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	found := []ExistingSite{}
	if forge == nil {
		return found, nil
	}
	// Netlify and GitHub are asked without holding the lock.
	sites, err := hosting.Sites(n.Token)
	if err != nil {
		return nil, err
	}
	_, main, err := forge.Branches(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, site := range sites {
		if !strings.EqualFold(site.Repo, repo) || s.ours(site.ID) || s.subsite(site.ID) {
			continue
		}
		found = append(found, ExistingSite{ID: site.ID, Name: site.Name, URL: site.URL, Branch: site.Branch, Main: site.Branch == "" || site.Branch == main})
	}
	slices.SortFunc(found, func(a, b ExistingSite) int { return strings.Compare(a.Name, b.Name) })
	return found, nil
}

// subsite reports whether a site on Netlify is what a subsite here is
// deployed to.
func (s *Store) subsite(siteID string) bool {
	for _, p := range s.projects {
		for _, st := range p.Steps {
			if st.Subsite != nil && st.Subsite.Site == siteID {
				return true
			}
		}
	}
	return false
}

// planExisting checks that a site that is on Netlify already can become an
// environment, before anything is changed anywhere: the account is there,
// the site is built from the project's repository on GitHub, it is no
// environment yet, and the branch is not the main one. It returns the
// account and the site.
func (s *Store) planExisting(p *Project, e Environment, branch string) (Netlify, HostSite, error) {
	fail := func(err error) (Netlify, HostSite, error) { return Netlify{}, HostSite{}, err }
	if p.forge == nil {
		return fail(fmt.Errorf("A site on Netlify is built from a repository on GitHub, and this project is made up: %w", ErrInvalid))
	}
	n, err := s.netlifyAccount(e.Netlify)
	if err != nil {
		return fail(fmt.Errorf("A site on Netlify needs an account there. An administrator adds one on the administration page: %w", ErrInvalid))
	}
	site, err := s.Hosting.Site(n.Token, e.Existing)
	if err != nil {
		return fail(err)
	}
	_, main, err := p.forge.Branches(p.ID)
	if err != nil {
		return fail(err)
	}
	switch {
	case !strings.EqualFold(site.Repo, p.Repo):
		return fail(fmt.Errorf("%s on Netlify is not built from %s: %w", site.Name, p.Repo, ErrInvalid))
	case site.Provider != "" && site.Provider != "github":
		return fail(fmt.Errorf("%s on Netlify is not built from GitHub: %w", site.Name, ErrInvalid))
	case s.ours(site.ID) || s.subsite(site.ID):
		return fail(fmt.Errorf("%s on Netlify is an environment here already: %w", site.Name, ErrInvalid))
	case branch == main:
		return fail(fmt.Errorf("Every merged change is on %s, so an environment cannot be deployed from it. Pick another branch, and %s is deployed from that one: %w", main, site.Name, ErrInvalid))
	}
	return n, site, nil
}

// builds checks that Netlify is told how to build a project: its repository
// has a netlify.toml. A site that is made from here gets no build settings
// of its own on Netlify, and without the file Netlify builds nothing: it
// publishes the repository's files as they are, where anyone can read them,
// and the website is not among them.
func builds(p *Project) error {
	head, err := p.forge.Head(p.ID)
	if err != nil {
		return err
	}
	tree, err := p.forge.Tree(p.ID, head)
	if err != nil {
		return err
	}
	if _, there := tree["netlify.toml"]; !there {
		return fmt.Errorf("%s has no netlify.toml, so Netlify would not build the website, and would publish the files of the repository as they are. Add one with the build command and the folder to publish, as in the templates from Sprintless: %w", p.Name, ErrInvalid)
	}
	return nil
}

func (s *Store) netlifyAccount(id string) (Netlify, error) {
	for _, n := range s.netlify {
		if n.ID == id && s.Hosting != nil {
			return n, nil
		}
	}
	return Netlify{}, fmt.Errorf("Netlify account %q: %w", id, ErrNotFound)
}

// routes is what a host site hands to subsites: each path with the address
// of the subsite, over every project. One that is offline has no path.
func (s *Store) routes(host string) map[string]string {
	routes := map[string]string{}
	for _, p := range s.projects {
		for _, st := range p.Steps {
			if st.Subsite != nil && st.Subsite.Host == host && st.Access != AccessOffline {
				routes[st.Subsite.Path] = st.Subsite.Target
			}
		}
	}
	return routes
}

// planSubsite checks that an environment can become a subsite, before
// anything is made anywhere: the account is there, the site it names can
// host subsites, and the path is free. It returns the account and the site.
func (s *Store) planSubsite(p *Project, e Environment) (Netlify, HostSite, error) {
	if p.forge == nil {
		return Netlify{}, HostSite{}, fmt.Errorf("A subsite is built from a repository on GitHub, and this project is made up: %w", ErrInvalid)
	}
	n, err := s.netlifyAccount(e.Netlify)
	if err != nil {
		return Netlify{}, HostSite{}, fmt.Errorf("A subsite needs an account on Netlify. An administrator adds one on the administration page: %w", ErrInvalid)
	}
	if !subsitePath.MatchString(e.Path) {
		return Netlify{}, HostSite{}, fmt.Errorf("The path is one word after a slash, in small letters, digits and hyphens, such as /podcast: %w", ErrInvalid)
	}
	host, err := s.Hosting.Site(n.Token, e.Site)
	if err != nil {
		return Netlify{}, HostSite{}, err
	}
	switch {
	case !host.Ready && s.ours(host.ID):
		return Netlify{}, HostSite{}, fmt.Errorf("%s needs to be deployed first. It can host subsites once a change is released to it with the edge function from Sprintless: %w", host.Name, ErrInvalid)
	case !host.Ready:
		return Netlify{}, HostSite{}, fmt.Errorf("%s is not ready for subsites. It needs the edge function from Sprintless, deployed once: %w", host.Name, ErrInvalid)
	case host.Installation == 0:
		return Netlify{}, HostSite{}, fmt.Errorf("%s is not built from GitHub through Netlify's app there, so Sprintless cannot have the subsite built the same way: %w", host.Name, ErrInvalid)
	case strings.EqualFold(host.Repo, p.Repo):
		return Netlify{}, HostSite{}, fmt.Errorf("%s is built from this repository itself: %w", host.Name, ErrInvalid)
	}
	for _, other := range s.projects {
		for _, st := range other.Steps {
			// One that is offline keeps its path, for when it is back.
			if st.Subsite != nil && st.Subsite.Host == host.ID && st.Subsite.Path == e.Path {
				return Netlify{}, HostSite{}, fmt.Errorf("%s is a subsite of %s already: %w", e.Path, host.Name, ErrInvalid)
			}
		}
	}
	// A subsite takes its path over, so a page of the site itself would be gone.
	answers, err := s.Hosting.Answers(host.URL + e.Path)
	if err != nil {
		return Netlify{}, HostSite{}, err
	}
	if answers {
		return Netlify{}, HostSite{}, fmt.Errorf("%s has a page at %s already, and a subsite would take its place: %w", host.Name, e.Path, ErrInvalid)
	}
	if err := builds(p); err != nil {
		return Netlify{}, HostSite{}, err
	}
	return n, host, nil
}

// subsiteName is what the site a subsite is deployed to is called on
// Netlify: the site that hosts it, then the path. Netlify takes 63 letters.
func subsiteName(host HostSite, path string) string {
	name := host.Name + "-" + strings.TrimPrefix(path, "/")
	if len(name) > 63 {
		name = strings.Trim(name[len(name)-63:], "-")
	}
	return name
}
