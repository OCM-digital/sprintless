package model

import (
	"errors"
	"strings"
	"testing"
)

func TestMakeHost(t *testing.T) {
	forge := &fakeForge{heads: map[string]string{"website": "h1"}, trees: map[string]map[string]File{"website@h1": {"index.html": {}}}}
	hosting := &fakeHosting{sites: map[string]HostSite{
		"ready":   {ID: "ready", Name: "ready", Ready: true, Repo: "org/website"},
		"plain":   {ID: "plain", Name: "plain", Repo: "org/website", Provider: "github", Branch: "main"},
		"folder":  {ID: "folder", Name: "folder", Repo: "org/website", Branch: "main", Base: "/web/"},
		"staging": {ID: "staging", Name: "staging", Repo: "org/website", Branch: "staging"},
		"theirs":  {ID: "theirs", Name: "theirs", Repo: "someone/website", Branch: "main"},
		"gitlab":  {ID: "gitlab", Name: "gitlab", Repo: "org/website", Provider: "gitlab"},
		"upload":  {ID: "upload", Name: "upload"},
	}}
	s := &Store{Forge: forge, Hosting: hosting}
	if err := s.AddNetlify("Acme", "token"); err != nil {
		t.Fatal(err)
	}
	account := s.NetlifyAccounts()[0]

	// The list says which sites can be made ready, and why the others not.
	sites, err := s.HostSites(account.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range sites {
		can := map[string]bool{"plain": true, "folder": true, "staging": true}[site.ID]
		if site.Enable != can || can && site.Source != "org/website" || !can && !site.Ready && site.Why == "" {
			t.Errorf("%s: %+v", site.ID, site)
		}
	}

	// The file is committed to the main branch, and the site is deploying.
	site, err := s.MakeHost(account.ID, "plain")
	if err != nil || !site.Deploying || forge.branch != "website main from h1" || len(forge.changes) != 1 || forge.changes[0].Path != "netlify/host.js" {
		t.Fatalf("plain: %+v, %v; committed %q %+v", site, err, forge.branch, forge.changes)
	}
	// A site in a folder of its repository gets it in that folder.
	if _, err := s.MakeHost(account.ID, "folder"); err != nil || forge.changes[0].Path != "web/netlify/host.js" {
		t.Errorf("in a folder: %v, %+v", err, forge.changes)
	}
	// With the file there already, nothing is committed again.
	forge.trees["website@h1"]["netlify/host.js"] = File{}
	forge.branch = ""
	if site, err := s.MakeHost(account.ID, "plain"); err != nil || !site.Deploying || forge.branch != "" {
		t.Errorf("with the file there: %+v, %v, committed %q", site, err, forge.branch)
	}
	// A site that is ready is left as it is.
	if site, err := s.MakeHost(account.ID, "ready"); err != nil || site.Deploying || forge.branch != "" {
		t.Errorf("ready: %+v, %v", site, err)
	}
	// What is not suited is refused, with the reason.
	for id, why := range map[string]string{"staging": "deployed from the branch staging", "theirs": "not in org on GitHub", "gitlab": "not on GitHub", "upload": "not built from a repository"} {
		if _, err := s.MakeHost(account.ID, id); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), why) || forge.branch != "" {
			t.Errorf("%s: %v, committed %q", id, err, forge.branch)
		}
	}
}
