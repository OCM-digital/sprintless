package model

import (
	"fmt"

	"github.com/OCM-digital/sprintless/internal/vault"
)

// PreviewID is the environment a change is shown running in before it is
// merged: a copy of the website of its own, on the Sprintless server.
const PreviewID = "preview"

// Preview is a change that is to be shown running: one that has been
// submitted, as a draft or ready, and is not merged yet. Whoever approves
// it looks at it there.
type Preview struct {
	Project string // the repository's name
	Repo    string // owner/name
	Item    string
	Title   string
	Branch  string
	// What the environment is called, and how many times its secrets have
	// changed: a preview runs with them, and is started again when they do.
	Environment string
	Secrets     int
	// Every approval the change waits for at its gate has been given, so
	// nobody needs to look at it right now.
	Approved bool
}

// Previews returns the changes that are to be shown running. A made-up
// project has no code to run, and a pipeline without the environment shows
// nothing.
func (s *Store) Previews() []Preview {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Preview
	if s.Forge == nil {
		return out
	}
	for _, p := range s.projects {
		env, err := p.environment(PreviewID)
		if err != nil {
			continue
		}
		for _, it := range p.Items {
			if it.Kind != "pr" || it.Branch == "" {
				continue
			}
			asked, given := 0, 0
			for _, c := range Evaluate(p, it).Checks {
				if c.Kind == KindApproval {
					asked++
					if c.Status == StatusPassed {
						given++
					}
				}
			}
			out = append(out, Preview{
				Project: p.ID, Repo: p.Repo, Item: it.ID, Title: it.Title, Branch: it.Branch,
				Environment: env.Name, Secrets: p.SecretVersions[PreviewID],
				Approved: asked > 0 && given == asked,
			})
		}
	}
	return out
}

// PreviewSecrets returns the secrets a project's previews run with, as a
// .env file. The vault records that the server fetched them.
func (s *Store) PreviewSecrets(projectID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return "", err
	}
	if s.Vault == nil || p.SecretVersions[PreviewID] == 0 {
		return "", nil
	}
	values, err := s.Vault.Get(projectID, PreviewID, "the Sprintless server, for a preview", vault.Fetched)
	if err != nil {
		return "", fmt.Errorf("the secrets of the previews of %s: %w", p.Name, err)
	}
	return EnvFile(values), nil
}
