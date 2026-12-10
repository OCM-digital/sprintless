package agent

import (
	"fmt"
	"strings"

	"github.com/OCM-digital/sprintless/internal/model"
)

// glimpse is what the agent saw of one of the developer's changes the last
// time it looked, to tell what has happened to it since.
type glimpse struct {
	title  string
	kind   string
	ref    string
	gate   string
	draft  bool
	checks map[string]string // per requirement: its status
}

func look(it model.ItemView) glimpse {
	g := glimpse{title: it.Title, kind: it.Kind, ref: it.Ref, gate: it.Gate, draft: it.Draft, checks: map[string]string{}}
	for _, c := range it.Checks {
		g.checks[c.RequirementID] = c.Status
	}
	return g
}

// notice says what has happened to the developer's changes since the agent
// last looked, wherever it was done: on the website, in another window, on
// the Sprintless server or on GitHub. The first look only takes note.
func (a *Agent) notice(p model.ProjectView) {
	if a.glimpses == nil {
		a.glimpses = map[string]map[string]glimpse{}
	}
	before, known := a.glimpses[p.ID]
	now := map[string]glimpse{}
	gates := map[string]string{}
	for _, s := range p.Steps {
		if s.Kind == model.StepGate {
			gates[s.ID] = s.Name
		}
	}
	for _, it := range p.Items {
		if it.Owner != a.Config.User {
			continue
		}
		g := look(it)
		now[it.ID] = g
		if !known {
			continue
		}
		was, had := before[it.ID]
		switch {
		case !had:
			a.say("%s: new change %q on the branch %s", p.Name, it.Title, it.Branch)
			continue
		case was.kind == "branch" && it.Kind == "pr":
			how := "submitted as a pull request " + it.Ref
			if it.Draft {
				how = "submitted as a draft pull request"
			}
			a.say("%s: %q was %s", p.Name, it.Title, how)
		case was.kind == "pr" && it.Kind == "branch":
			a.say("%s: %q is back in development", p.Name, it.Title)
		case was.kind != "release" && it.Kind == "release":
			a.say("%s: %q was merged, as %s", p.Name, it.Title, it.Ref)
		case was.draft && !it.Draft:
			a.say("%s: %q was marked ready, as pull request %s", p.Name, it.Title, it.Ref)
		case was.gate != it.Gate && it.Gate != "":
			a.say("%s: %q moved on to %s", p.Name, it.Title, gates[it.Gate])
		}
		// How the checks went that are not run here: this machine says so
		// itself of the ones it runs.
		if was.gate != it.Gate {
			continue
		}
		for _, c := range it.Checks {
			if c.RunsOn == model.RunnerDeveloper || was.checks[c.RequirementID] == c.Status {
				continue
			}
			switch c.Status {
			case model.StatusPassed, model.StatusFailed:
				a.say("%s: %s of %q %s%s", p.Name, checkName(c), it.Title, c.Status, summary(c.Summary))
			case model.StatusRunning:
				a.say("%s: %s of %q is running%s", p.Name, checkName(c), it.Title, summary(c.Summary))
			}
		}
	}
	if known {
		for id, was := range before {
			if _, still := now[id]; !still && was.kind != "release" {
				a.say("%s: %q is gone", p.Name, was.title)
			}
		}
	}
	a.glimpses[p.ID] = now
}

func checkName(c model.Check) string {
	if c.Kind == model.KindSuite {
		return "test-" + c.Name
	}
	return c.Name
}

func summary(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	return fmt.Sprintf(" (%s)", s)
}
