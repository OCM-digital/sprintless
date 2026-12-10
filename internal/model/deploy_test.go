package model

import (
	"testing"
)

// A release to a site on Netlify is followed until Netlify says it is out;
// one to a branch something else deploys from is only known to be sent.
func TestReleaseIsFollowed(t *testing.T) {
	forge := &fakeForge{trees: map[string]map[string]File{"podcast@": {"netlify.toml": {}}}}
	hosting := &fakeHosting{
		sites:   map[string]HostSite{"main": {ID: "main", Name: "acme", URL: "https://acme.example", Ready: true, Installation: 7, Repo: "org/website", AccountSlug: "acme"}},
		deploys: map[string]HostDeploy{},
	}
	s, err := OpenStore("", forge)
	if err != nil {
		t.Fatal(err)
	}
	s.Hosting = hosting
	snap := Snapshot{ID: "podcast", Name: "podcast", Repo: "org/podcast", Members: []string{"anna"}, Suites: []string{"unit"}, Commands: []string{"setup", "up", "package"}}
	s.Apply([]string{"anna"}, []Repository{{Name: "podcast"}}, []Snapshot{snap})
	s.AddMachine("anna", "laptop")
	if err := s.AddNetlify("Acme", "nfp_0123456789"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddEnvironment("podcast", Environment{Kind: EnvBranch, Name: "Test", Branch: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddEnvironment("podcast", Environment{Kind: EnvNetlifySubsite, Name: "Production", Branch: "release", Netlify: "acme", Site: "main", Path: "/podcast"}); err != nil {
		t.Fatal(err)
	}
	if s.CheckDeploys() {
		t.Error("something changed with nothing on its way")
	}
	v, err := s.Start("podcast", Change{Name: "Episode list", Owner: "anna", Machine: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if v, err = s.OpenPullRequest("podcast", v.Items[0].ID, false); err != nil {
		t.Fatal(err)
	}
	test, production := envOf(t, v, "test"), envOf(t, v, "production")
	if test.Deploy == nil || test.Deploy.State != DeploySent {
		t.Errorf("a branch something else deploys from: %+v", test.Deploy)
	}
	if production.Deploy == nil || production.Deploy.State != DeployRunning || production.Deploy.Commit == "" {
		t.Fatalf("a site on Netlify: %+v", production.Deploy)
	}
	site, commit := production.Subsite.Site, production.Deploy.Commit
	if log, _ := s.Releases("podcast", "production"); len(log) != 1 || log[0].State != DeployRunning || log[0].Out != nil {
		t.Fatalf("the log while it is on its way: %+v", log)
	}

	// Netlify has not heard of it yet, then builds it, then has it out.
	if s.CheckDeploys() {
		t.Error("something changed though Netlify said nothing")
	}
	hosting.deploys[site+" "+commit] = HostDeploy{Found: true, State: "building", URL: "https://app.netlify.example/deploys/1"}
	if !s.CheckDeploys() {
		t.Error("Netlify building it changed nothing")
	}
	if d := envOf(t, s.Projects()[0], "production").Deploy; d.State != DeployRunning || d.Doing != "building" || d.URL == "" {
		t.Errorf("while Netlify builds: %+v", d)
	}
	hosting.deploys[site+" "+commit] = HostDeploy{Found: true, State: "ready"}
	if !s.CheckDeploys() || s.CheckDeploys() {
		t.Error("it is told once that it is out")
	}
	if d := envOf(t, s.Projects()[0], "production").Deploy; d.State != DeployDone || d.Done == nil || d.Doing != "" {
		t.Errorf("out: %+v", d)
	}
	if log, _ := s.Releases("podcast", "production"); log[0].State != DeployDone || log[0].Out == nil {
		t.Errorf("the log when it is out: %+v", log[0])
	}
	if log, _ := s.Releases("podcast", "test"); len(log) != 1 || log[0].State != DeploySent {
		t.Errorf("the log of the branch: %+v", log)
	}
}
