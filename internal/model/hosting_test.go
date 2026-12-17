package model

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeHosting is a Netlify with one account's sites in it.
type fakeHosting struct {
	sites   map[string]HostSite
	pages   map[string]bool              // the addresses that answer already
	made    []string                     // the subsites made: name, repository, branch and path
	routes  map[string]map[string]string // per host site, what it was last told
	refuse  error                        // what the token is met with
	routing error                        // what handing paths over is met with
	deploys map[string]HostDeploy        // per site and commit, what is said of the deploy
	access  map[string]string            // per site, who it was last said can see it
}

func (f *fakeHosting) Deploy(token, siteID, commit string) (HostDeploy, error) {
	return f.deploys[siteID+" "+commit], nil
}

func (f *fakeHosting) Sites(token string) ([]HostSite, error) {
	sites := []HostSite{}
	for _, s := range f.sites {
		sites = append(sites, s)
	}
	return sites, f.refuse
}

func (f *fakeHosting) Site(token, id string) (HostSite, error) {
	s, ok := f.sites[id]
	if !ok {
		return HostSite{}, ErrNotFound
	}
	return s, nil
}

func (f *fakeHosting) Answers(address string) (bool, error) { return f.pages[address], nil }

func (f *fakeHosting) CreateSubsite(token string, host HostSite, name, repo, branch, path string) (HostSite, error) {
	f.made = append(f.made, name+" "+repo+" "+branch+" "+path)
	return HostSite{ID: "id-" + name, Name: name, URL: "https://" + name + ".netlify.app"}, nil
}

func (f *fakeHosting) Domains(token string) ([]HostDomain, error) {
	return []HostDomain{
		{ID: "zone", Name: "example.com", AccountSlug: "acme", Taken: []string{"www.example.com"}},
		{ID: "zone2", Name: "private.com", AccountSlug: "acme"},
	}, f.refuse
}

func (f *fakeHosting) CreateSite(token string, domain HostDomain, name, address, repo, branch string) (HostSite, error) {
	f.made = append(f.made, name+" "+address+" "+repo+" "+branch)
	return HostSite{ID: "id-" + name, Name: name, URL: "https://" + address}, nil
}

func (f *fakeHosting) SetBranch(token, siteID, branch string) error {
	if f.refuse != nil {
		return f.refuse
	}
	site := f.sites[siteID]
	site.Branch = branch
	f.sites[siteID] = site
	return nil
}

func (f *fakeHosting) SetAccess(token, siteID, from, to string) error {
	if f.refuse != nil {
		return f.refuse
	}
	if f.access == nil {
		f.access = map[string]string{}
	}
	f.access[siteID] = to
	return nil
}

func (f *fakeHosting) HostFile() (string, []byte) { return "netlify/host.js", []byte("host") }

func (f *fakeHosting) SetRoutes(token, siteID string, routes map[string]string) error {
	if f.routing != nil {
		return f.routing
	}
	if f.routes == nil {
		f.routes = map[string]map[string]string{}
	}
	f.routes[siteID] = routes
	return nil
}

// A subsite gets a site of its own on Netlify, and the site that hosts it
// hands the path over; taking it out of the pipeline takes the path back.
func TestNetlifySubsite(t *testing.T) {
	forge := &fakeForge{}
	hosting := &fakeHosting{
		sites: map[string]HostSite{
			"main":  {ID: "main", Name: "acme", URL: "https://acme.example", Ready: true, Installation: 7, Repo: "org/website", AccountSlug: "acme"},
			"plain": {ID: "plain", Name: "plain", URL: "https://plain.example", Installation: 7},
		},
		pages: map[string]bool{"https://acme.example/about": true},
	}
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := OpenStore(path, forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Hosting = hosting
	for _, name := range []string{"podcast", "shop"} {
		snap := Snapshot{ID: name, Name: name, Repo: "org/" + name, Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
		s.Apply([]string{"anna"}, []Repository{{Name: "podcast"}, {Name: "shop"}}, []Snapshot{snap})
	}
	if len(s.Projects()) != 2 {
		t.Fatalf("the projects were not added: %+v", s.Projects())
	}

	// A token Netlify does not take is never kept.
	hosting.refuse = errors.New("no")
	if err := s.AddNetlify("Acme", "nfp_wrong"); err == nil || len(s.NetlifyAccounts()) != 0 {
		t.Fatalf("a token that does not work was kept: %v", err)
	}
	hosting.refuse = nil
	if err := s.AddNetlify("Acme", "nfp_0123456789"); err != nil {
		t.Fatal(err)
	}
	if got := s.NetlifyAccounts(); len(got) != 1 || got[0].ID != "acme" || got[0].Ending != "6789" {
		t.Fatalf("the account: %+v", got)
	}

	env := Environment{Kind: EnvNetlifySubsite, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/podcast"}
	for what, e := range map[string]Environment{
		"an account nobody added":       {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "other", Site: "main", Path: "/podcast"},
		"a site that is not ready":      {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Site: "plain", Path: "/podcast"},
		"a path of two parts":           {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/pod/cast"},
		"a path the site has a page at": {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/about"},
	} {
		if _, err := s.AddEnvironment("podcast", e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s was taken: %v", what, err)
		}
	}
	// Netlify builds nothing for a repository that does not say how.
	forge.heads = map[string]string{"podcast": "p1", "shop": "s1"}
	if _, err := s.AddEnvironment("podcast", env); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "netlify.toml") {
		t.Errorf("a repository without a netlify.toml was taken: %v", err)
	}
	if len(forge.branches) != 0 || len(hosting.made) != 0 {
		t.Fatalf("something was made for an environment that was refused: %v %v", forge.branches, hosting.made)
	}
	forge.trees = map[string]map[string]File{"podcast@p1": {"netlify.toml": {}}, "shop@s1": {"netlify.toml": {}}}

	// Typed without its slash, the path is the same.
	env.Path = "podcast"
	v, err := s.AddEnvironment("podcast", env)
	if err != nil {
		t.Fatal(err)
	}
	last := v.Steps[len(v.Steps)-1]
	want := &Subsite{Netlify: "acme", Host: "main", HostName: "acme", Path: "/podcast", Site: "id-acme-podcast", Target: "https://acme-podcast.netlify.app"}
	if last.URL != "acme.example/podcast" || last.Branch != "release" || !reflect.DeepEqual(last.Subsite, want) {
		t.Errorf("the environment: %+v %+v", last, last.Subsite)
	}
	if !reflect.DeepEqual(hosting.made, []string{"acme-podcast org/podcast release /podcast"}) {
		t.Errorf("the site that was made: %v", hosting.made)
	}
	if !reflect.DeepEqual(hosting.routes["main"], map[string]string{"/podcast": "https://acme-podcast.netlify.app"}) {
		t.Errorf("the paths handed over: %v", hosting.routes)
	}

	// The path is taken now, also for another project.
	if _, err := s.AddEnvironment("shop", Environment{Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/podcast"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a path was handed to two subsites: %v", err)
	}
	if _, err := s.AddEnvironment("shop", Environment{Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/shop"}); err != nil {
		t.Fatal(err)
	}
	if len(hosting.routes["main"]) != 2 {
		t.Errorf("the second subsite took the place of the first: %v", hosting.routes)
	}

	// An account a subsite is on stays, and the token is kept between runs.
	if err := s.RemoveNetlify("acme"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an account in use was removed: %v", err)
	}
	again, err := OpenStore(path, forge)
	if err != nil {
		t.Fatal(err)
	}
	again.Hosting = hosting
	if got := again.NetlifyAccounts(); len(got) != 1 || got[0].Ending != "6789" {
		t.Errorf("the account was not kept: %+v", got)
	}

	// When Netlify will not take the paths back, the environment stays.
	hosting.routing = errors.New("down")
	if _, err := s.RemoveEnvironment("podcast", "production"); err == nil {
		t.Error("the environment was taken out though its path was not taken back")
	}
	hosting.routing = nil
	if _, err := s.RemoveEnvironment("podcast", "production"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hosting.routes["main"], map[string]string{"/shop": "https://acme-shop.netlify.app"}) {
		t.Errorf("the paths after one was taken back: %v", hosting.routes)
	}
	if _, err := s.RemoveEnvironment("shop", "production"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveNetlify("acme"); err != nil {
		t.Errorf("an account nothing is on could not be removed: %v", err)
	}
}

// A site of its own on Netlify gets an address under a domain whose DNS is
// there. An environment can be renamed afterwards; its kind, its branch and
// its address stay.
func TestNetlifySite(t *testing.T) {
	forge := &fakeForge{}
	hosting := &fakeHosting{}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Hosting = hosting
	for _, name := range []string{"website", "shop"} {
		snap := Snapshot{ID: name, Name: name, Repo: "org/" + name, Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
		s.Apply([]string{"anna"}, []Repository{{Name: "website"}, {Name: "shop"}}, []Snapshot{snap})
	}
	if err := s.AddNetlify("Acme", "nfp_0123456789"); err != nil {
		t.Fatal(err)
	}
	forge.heads = map[string]string{"website": "m1"}
	// No domain is offered until an administrator has added it, and only
	// one whose DNS is on Netlify can be added.
	if d, err := s.HostDomains("acme"); err != nil || len(d) != 0 {
		t.Fatalf("domains nobody added: %+v %v", d, err)
	}
	if _, err := s.AddEnvironment("website", Environment{Kind: EnvNetlifySite, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: "new"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a site under a domain nobody added was taken: %v", err)
	}
	if err := s.SetNetlifyDomain("acme", "other.com", true); !errors.Is(err, ErrInvalid) {
		t.Errorf("a domain that is not on Netlify was switched on: %v", err)
	}
	if err := s.SetNetlifyDomain("other", "example.com", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a domain was switched on in an account nobody added: %v", err)
	}
	// With all of them switched on every domain is offered, and switched
	// off again only the ones that were picked are.
	if err := s.SetNetlifyAllDomains("acme", true); err != nil {
		t.Fatal(err)
	}
	if d, err := s.HostDomains("acme"); err != nil || len(d) != 2 {
		t.Fatalf("all domains: %+v %v", d, err)
	}
	if got := s.NetlifyAccounts(); !got[0].AllDomains {
		t.Fatalf("the account: %+v", got)
	}
	if err := s.SetNetlifyAllDomains("acme", false); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.SetNetlifyDomain("acme", " Example.com ", true); err != nil {
			t.Fatal(err)
		}
	}
	want := []NetlifyDomain{{Name: "example.com", Allowed: true}, {Name: "private.com"}}
	if got, err := s.NetlifyDomains("acme"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the domains to pick among: %+v %v", got, err)
	}
	if d, err := s.HostDomains("acme"); err != nil || len(d) != 1 || d[0].Name != "example.com" {
		t.Fatalf("domains: %+v %v", d, err)
	}
	if got := s.NetlifyAccounts(); !reflect.DeepEqual(got[0].Domains, []string{"example.com"}) {
		t.Fatalf("the account's domains: %+v", got)
	}
	env := Environment{Kind: EnvNetlifySite, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: "new", By: "anna"}
	for what, e := range map[string]Environment{
		"a domain that is not on Netlify": {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "other.com", Subdomain: "new"},
		"a domain nobody added":           {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "private.com", Subdomain: "new"},
		"a name with an empty part":       {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: "a..b"},
		"a name that ends in a dot":       {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: "a."},
		"a name that is too long":         {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: strings.Repeat("a", 30) + "." + strings.Repeat("b", 30)},
		"a name that is in use":           {Kind: env.Kind, Name: "Production", Branch: "release", Netlify: "acme", Domain: "example.com", Subdomain: "www"},
	} {
		if _, err := s.AddEnvironment("website", e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s was taken: %v", what, err)
		}
	}
	// Netlify builds nothing for a repository that does not say how.
	if _, err := s.AddEnvironment("website", env); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "netlify.toml") {
		t.Errorf("a repository without a netlify.toml was taken: %v", err)
	}
	if len(forge.branches) != 0 || len(hosting.made) != 0 {
		t.Fatalf("something was made for an environment that was refused: %v %v", forge.branches, hosting.made)
	}
	forge.heads["shop"] = "s1"
	forge.trees = map[string]map[string]File{"website@m1": {"netlify.toml": {}}, "shop@s1": {"netlify.toml": {}}}
	v, err := s.AddEnvironment("website", env)
	if err != nil {
		t.Fatal(err)
	}
	last := v.Steps[len(v.Steps)-1]
	wantSite := &HostedSite{Netlify: "acme", Site: "id-new-example-com", Name: "new-example-com", Address: "new.example.com"}
	if last.URL != "new.example.com" || last.Branch != "release" || !reflect.DeepEqual(last.Site, wantSite) {
		t.Errorf("the environment: %+v %+v", last, last.Site)
	}
	if !reflect.DeepEqual(hosting.made, []string{"new-example-com new.example.com org/website release"}) {
		t.Errorf("the site that was made: %v", hosting.made)
	}
	// Its repository lacks what a site needs to host subsites, so a change
	// that adds it waits in the pipeline, as whoever added the site.
	if forge.branch != "website host-subsites from m1" || len(forge.changes) != 1 || forge.changes[0].Path != "netlify/host.js" || string(forge.changes[0].Data) != "host" {
		t.Errorf("committed %s: %+v", forge.branch, forge.changes)
	}
	if n := len(v.Items); n != 1 || v.Items[0].Title != "Host subsites" || v.Items[0].Owner != "anna" || v.Items[0].Ref != "host-subsites" {
		t.Errorf("the change: %+v", v.Items)
	}
	// Until it is deployed with that, a subsite of it has to wait; the site
	// is told apart from one that is not ours.
	hosting.sites = map[string]HostSite{"id-new-example-com": {ID: "id-new-example-com", Name: "new-example-com", Installation: 7, Repo: "org/website"}, "plain": {ID: "plain", Name: "plain"}}
	sites, _ := s.HostSites("acme")
	for _, site := range sites {
		if site.Ours != (site.ID == "id-new-example-com") {
			t.Errorf("ours: %+v", site)
		}
	}
	_, err = s.AddEnvironment("shop", Environment{Kind: EnvNetlifySubsite, Name: "Sub", Branch: "sub", Netlify: "acme", Site: "id-new-example-com", Path: "/shop"})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "needs to be deployed first") {
		t.Errorf("a subsite of a site that is not deployed: %v", err)
	}

	// The address is taken now, also for another project, and the account stays.
	if _, err := s.AddEnvironment("shop", env); !errors.Is(err, ErrInvalid) {
		t.Errorf("an address was given to two sites: %v", err)
	}
	if err := s.RemoveNetlify("acme"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an account in use was removed: %v", err)
	}

	// An address can have several names before the domain.
	v, err = s.AddEnvironment("shop", Environment{Kind: EnvNetlifySite, Name: "Test", Branch: "test", Netlify: "acme", Domain: "example.com", Subdomain: "test1.staging"})
	if err != nil {
		t.Fatal(err)
	}
	if e := v.Steps[len(v.Steps)-1]; e.URL != "test1.staging.example.com" || e.Site.Name != "test1-staging-example-com" {
		t.Errorf("an address of several names: %+v %+v", e, e.Site)
	}

	// A domain taken off the list is not offered any more; the site that has
	// an address under it keeps it.
	for _, d := range []string{"private.com", "example.com"} {
		if err := s.SetNetlifyDomain("acme", d, false); err != nil {
			t.Fatal(err)
		}
	}
	if d, err := s.HostDomains("acme"); err != nil || len(d) != 0 {
		t.Errorf("domains after one was removed: %+v %v", d, err)
	}

	// Renamed, its gate and its release are renamed with it. Netlify
	// decides its address, so that stays.
	if _, err := s.UpdateEnvironment("website", "production", Environment{Name: " "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no name: %v", err)
	}
	if _, err := s.UpdateEnvironment("website", "local", Environment{Name: "Mine"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an environment every project has was changed: %v", err)
	}
	v, err = s.UpdateEnvironment("website", "production", Environment{Name: "Live", URL: "elsewhere.example", Branch: "other", Kind: EnvBranch})
	if err != nil {
		t.Fatal(err)
	}
	n := len(v.Steps)
	if e := v.Steps[n-1]; e.ID != "production" || e.Name != "Live" || e.URL != "new.example.com" || e.Branch != "release" || e.Site == nil {
		t.Errorf("the environment: %+v", e)
	}
	if v.Steps[n-2].Name != "Release to Live" || v.Steps[n-3].Name != "Before release to Live" {
		t.Errorf("the gate and the release: %q, %q", v.Steps[n-3].Name, v.Steps[n-2].Name)
	}
	// One that is only deployed from a branch can be seen wherever it is said to.
	if _, err := s.AddEnvironment("shop", Environment{Kind: EnvBranch, Name: "Staging", Branch: "staging"}); err != nil {
		t.Fatal(err)
	}
	v, err = s.UpdateEnvironment("shop", "staging", Environment{Name: "Staging", URL: "staging.example"})
	if err != nil || v.Steps[len(v.Steps)-1].URL != "staging.example" {
		t.Errorf("the address: %+v %v", v.Steps[len(v.Steps)-1], err)
	}
}

// A subsite that is taken offline has no path at its host until it is back,
// and keeps the path meanwhile.
func TestSetAccess(t *testing.T) {
	forge := &fakeForge{heads: map[string]string{"podcast": "p1"}, trees: map[string]map[string]File{"podcast@p1": {"netlify.toml": {}}}}
	hosting := &fakeHosting{sites: map[string]HostSite{
		"main": {ID: "main", Name: "acme", URL: "https://acme.example", Ready: true, Installation: 7, Repo: "org/website", AccountSlug: "acme"},
	}}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Hosting = hosting
	s.Apply([]string{"anna"}, []Repository{{Name: "podcast"}}, []Snapshot{{ID: "podcast", Name: "podcast", Repo: "org/podcast", Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}})
	if err := s.AddNetlify("Acme", "nfp_0123456789"); err != nil {
		t.Fatal(err)
	}
	env := Environment{Kind: EnvNetlifySubsite, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/podcast"}
	if _, err := s.AddEnvironment("podcast", env); err != nil {
		t.Fatal(err)
	}
	last := func(v ProjectView) Step { return v.Steps[len(v.Steps)-1] }

	v, err := s.SetAccess("podcast", "production", AccessPrivate)
	if err != nil || last(v).Access != AccessPrivate || hosting.access["id-acme-podcast"] != AccessPrivate {
		t.Fatalf("made private: %v, %+v, %v", err, last(v), hosting.access)
	}
	if len(hosting.routes["main"]) != 1 {
		t.Errorf("a private subsite lost its path: %v", hosting.routes)
	}
	v, err = s.SetAccess("podcast", "production", AccessOffline)
	if err != nil || last(v).Access != AccessOffline || hosting.access["id-acme-podcast"] != AccessOffline {
		t.Fatalf("taken offline: %v, %+v, %v", err, last(v), hosting.access)
	}
	if len(hosting.routes["main"]) != 0 {
		t.Errorf("a subsite that is offline kept its path: %v", hosting.routes)
	}
	// The path is still its own.
	env.Name, env.Branch = "Other", "other"
	if _, err := s.AddEnvironment("podcast", env); !errors.Is(err, ErrInvalid) {
		t.Errorf("the path of a subsite that is offline was given away: %v", err)
	}
	v, err = s.SetAccess("podcast", "production", AccessPublic)
	if err != nil || last(v).Access != AccessPublic || hosting.routes["main"]["/podcast"] != "https://acme-podcast.netlify.app" {
		t.Fatalf("put back: %v, %+v, %v", err, last(v), hosting.routes)
	}
	// What Netlify refuses is not written down.
	hosting.refuse = errors.New("no")
	if v, err = s.SetAccess("podcast", "production", AccessPrivate); err == nil || s.Projects()[0].Steps[len(s.Projects()[0].Steps)-1].Access != AccessPublic {
		t.Errorf("a refusal was written down: %v", err)
	}
	hosting.refuse = nil
	if _, err := s.SetAccess("podcast", "production", "secret"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a made-up kind of access was taken: %v", err)
	}
	if _, err := s.SetAccess("podcast", "local", AccessOffline); !errors.Is(err, ErrInvalid) {
		t.Errorf("an environment that is not on Netlify was taken offline: %v", err)
	}
}

// A site that is on Netlify already becomes an environment as it is, and is
// deployed from the branch that releasing moves.
func TestExistingSite(t *testing.T) {
	forge := &fakeForge{heads: map[string]string{"website": "m1"}}
	hosting := &fakeHosting{sites: map[string]HostSite{
		"live":  {ID: "live", Name: "acme", URL: "https://www.acme.example", Repo: "Org/Website", Provider: "github", Branch: "main"},
		"other": {ID: "other", Name: "shop", URL: "https://shop.example", Repo: "org/shop", Provider: "github", Branch: "main"},
	}}
	s, err := OpenStore(filepath.Join(t.TempDir(), "state.json"), forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Hosting = hosting
	s.Apply([]string{"anna"}, []Repository{{Name: "website"}}, []Snapshot{{ID: "website", Name: "website", Repo: "org/website", Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}})
	if err := s.AddNetlify("Acme", "nfp_0123456789"); err != nil {
		t.Fatal(err)
	}
	found, err := s.ExistingSites("website", "acme")
	if err != nil || len(found) != 1 || found[0].ID != "live" || !found[0].Main {
		t.Fatalf("the sites built from the repository: %+v, %v", found, err)
	}
	env := Environment{Kind: EnvNetlifySite, Name: "Production", Branch: "main", Netlify: "acme", Existing: "live"}
	if _, err := s.AddEnvironment("website", env); !errors.Is(err, ErrInvalid) {
		t.Errorf("an environment deployed from the main branch was taken: %v", err)
	}
	env.Existing, env.Branch = "other", "release"
	if _, err := s.AddEnvironment("website", env); !errors.Is(err, ErrInvalid) {
		t.Errorf("a site built from another repository was taken: %v", err)
	}
	env.Existing = "live"
	v, err := s.AddEnvironment("website", env)
	if err != nil {
		t.Fatal(err)
	}
	last := v.Steps[len(v.Steps)-1]
	want := &HostedSite{Netlify: "acme", Site: "live", Name: "acme", Address: "www.acme.example"}
	if !reflect.DeepEqual(last.Site, want) || last.URL != "www.acme.example" || last.Branch != "release" {
		t.Errorf("the environment: %+v, site %+v", last, last.Site)
	}
	if len(hosting.made) != 0 || hosting.sites["live"].Branch != "release" {
		t.Errorf("made %v, and the site is deployed from %q", hosting.made, hosting.sites["live"].Branch)
	}
	// It is not offered, or taken, a second time.
	if found, _ := s.ExistingSites("website", "acme"); len(found) != 0 {
		t.Errorf("a site that is an environment was offered again: %+v", found)
	}
	env.Name, env.Branch = "Again", "again"
	if _, err := s.AddEnvironment("website", env); !errors.Is(err, ErrInvalid) {
		t.Errorf("a site was taken twice: %v", err)
	}
}
