package model

import (
	"fmt"
	"time"
)

// How a release to an environment is going.
const (
	// DeployRunning: the branch is moved, and what hosts the environment is
	// building and putting out what it holds.
	DeployRunning = "deploying"
	DeployDone    = "done"
	DeployFailed  = "failed"
	// DeploySent: the branch is moved, and that is all Sprintless can know.
	// Whatever deploys from the branch takes it from there.
	DeploySent = "sent"
)

// Deploy is how the latest release to an environment is going: the commit
// that was sent there, and whether it is out yet.
type Deploy struct {
	Commit string    `json:"commit"`
	State  string    `json:"state"`
	Since  time.Time `json:"since"`
	// When it was out, or had failed.
	Done *time.Time `json:"done,omitempty"`
	// What the host says it is doing right now, such as building.
	Doing string `json:"doing,omitempty"`
	// Why it failed, and where the host shows the deploy.
	Problem string `json:"problem,omitempty"`
	URL     string `json:"url,omitempty"`
	// The entry in the release log that it is the deploy of.
	Release int `json:"release,omitempty"`
}

// HostDeploy is what a host says about its deploy of a commit.
type HostDeploy struct {
	Found   bool   // the host has a deploy of the commit
	State   string // as the host calls it: building, ready, error and so on
	Problem string
	URL     string // where the host shows it
}

// How long a host is given to put a commit out before the release counts
// as failed.
const deployWaits = 30 * time.Minute

// deploying notes that a commit was just sent to an environment, and
// returns how that stands: followed where Sprintless can ask the host.
func (p *Project) deploying(env *Step, commit string, release int) string {
	state := DeploySent
	if env.Site != nil || env.Subsite != nil {
		state = DeployRunning
	}
	env.Deploy = &Deploy{Commit: commit, State: state, Since: time.Now().UTC(), Release: release}
	return state
}

// CheckDeploys asks the hosts how the releases that are on their way are
// going, and writes down the ones that are out or have failed. It reports
// whether anything changed.
func (s *Store) CheckDeploys() bool {
	type watch struct {
		project, env, token, site, commit string
		since                             time.Time
	}
	s.mu.Lock()
	hosting := s.Hosting
	var watches []watch
	for _, p := range s.projects {
		for _, st := range p.Steps {
			if st.Kind != StepEnvironment || st.Deploy == nil || st.Deploy.State != DeployRunning {
				continue
			}
			account, site := "", ""
			switch {
			case st.Subsite != nil:
				account, site = st.Subsite.Netlify, st.Subsite.Site
			case st.Site != nil:
				account, site = st.Site.Netlify, st.Site.Site
			}
			w := watch{project: p.ID, env: st.ID, site: site, commit: st.Deploy.Commit, since: st.Deploy.Since}
			if n, err := s.netlifyAccount(account); err == nil {
				w.token = n.Token
			}
			watches = append(watches, w)
		}
	}
	s.mu.Unlock()
	if len(watches) == 0 {
		return false
	}
	answers := make([]HostDeploy, len(watches))
	for i, w := range watches {
		if hosting != nil && w.token != "" && w.site != "" {
			answers[i], _ = hosting.Deploy(w.token, w.site, w.commit)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i, w := range watches {
		p, err := s.project(w.project)
		if err != nil {
			continue
		}
		env, err := p.environment(w.env)
		// Something else may have been released there in the meantime.
		if err != nil || env.Deploy == nil || env.Deploy.Commit != w.commit || env.Deploy.State != DeployRunning {
			continue
		}
		d, got, now := env.Deploy, answers[i], time.Now().UTC()
		before := *d
		if got.URL != "" {
			d.URL = got.URL
		}
		switch {
		case got.Found && got.State == "ready":
			d.State, d.Done, d.Doing = DeployDone, &now, ""
		case got.Found && got.State == "error":
			d.State, d.Done, d.Doing = DeployFailed, &now, ""
			d.Problem = got.Problem
			if d.Problem == "" {
				d.Problem = "Netlify could not build it."
			}
		case time.Since(w.since) > deployWaits:
			d.State, d.Done, d.Doing = DeployFailed, &now, ""
			d.Problem = fmt.Sprintf("Netlify has not put the commit out in %s. Look at the site's deploys on Netlify.", deployWaits)
		case got.Found:
			d.Doing = got.State
		}
		if d.State == before.State && d.Doing == before.Doing && d.URL == before.URL {
			continue
		}
		changed = true
		// The release log says how it ended too.
		for j := range p.Releases {
			if r := &p.Releases[j]; r.ID == d.Release && d.State != DeployRunning {
				r.State, r.Out, r.Problem, r.URL = d.State, d.Done, d.Problem, d.URL
			}
		}
	}
	if changed {
		s.save()
	}
	return changed
}
