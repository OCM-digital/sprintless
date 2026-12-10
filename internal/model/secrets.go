package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/OCM-digital/sprintless/internal/vault"
)

// Grant is who something is allowed for: anyone with a role, or one person.
// Only one of them is set.
type Grant struct {
	Role string `json:"role,omitempty"`
	User string `json:"user,omitempty"`
}

// SecretAccess is who may see the secrets of an environment, and who may
// change them. Whoever may change them may see them. The person who created
// the project may both, always, and is the one who decides for the others.
type SecretAccess struct {
	View []Grant `json:"view"`
	Edit []Grant `json:"edit"`
	// GitHub is true when GitHub is given a copy, as the secrets of an
	// environment there of the same name, for what runs in GitHub Actions.
	GitHub bool `json:"github,omitempty"`
}

// SecretKeeper is GitHub as somewhere secrets can be copied to.
type SecretKeeper interface {
	// KeepsSecrets reports whether secrets can be copied there at all.
	KeepsSecrets() bool
	SetEnvironmentSecrets(name, environment string, values map[string]string, gone []string) error
}

// CopiesSecrets reports whether GitHub can be given a copy of the secrets of
// an environment. It cannot for made-up projects, nor where a Gitea stands
// in for GitHub, since Gitea has no secrets per environment.
func (s *Store) CopiesSecrets() bool {
	keeper, ok := s.Forge.(SecretKeeper)
	return ok && keeper.KeepsSecrets()
}

// copySecrets gives GitHub the secrets of an environment as they are now,
// and has it drop the names in gone. It is called with the lock held.
func (s *Store) copySecrets(p *Project, envID, by string, gone []string) error {
	keeper, ok := s.Forge.(SecretKeeper)
	if !ok {
		return fmt.Errorf("These projects are made up, so there is no GitHub to copy secrets to: %w", ErrInvalid)
	}
	if !keeper.KeepsSecrets() {
		return fmt.Errorf("The Gitea that stands in for GitHub here has no secrets per environment, so they cannot be copied there: %w", ErrInvalid)
	}
	values, err := s.Vault.Get(p.ID, envID, by, vault.Copied)
	if err != nil {
		return err
	}
	return keeper.SetEnvironmentSecrets(p.ID, envID, values, gone)
}

// A secret is named the way a variable in a .env file is.
var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// The most a value can be, and how many an environment can have.
const (
	secretLongest = 64 << 10
	secretsMost   = 500
)

func granted(grants []Grant, person Person) bool {
	return slices.ContainsFunc(grants, func(g Grant) bool {
		return g.User != "" && g.User == person.Name || g.Role != "" && slices.Contains(person.Roles, g.Role)
	})
}

// environment returns the environment of a project with the ID.
func (p *Project) environment(id string) (*Step, error) {
	for i := range p.Steps {
		if s := &p.Steps[i]; s.Kind == StepEnvironment && s.ID == id {
			return s, nil
		}
	}
	return nil, fmt.Errorf("environment %q: %w", id, ErrNotFound)
}

// maySecrets reports whether the person may see the secrets of an
// environment, or change them. On a server nobody signs in to, by is empty
// and anyone may. An administrator always may: nobody can take that away.
func (s *Store) maySecrets(p *Project, envID, by string, edit bool) bool {
	if by == "" || by == p.Creator {
		return true
	}
	i := slices.IndexFunc(s.people, func(x Person) bool { return x.Name == by })
	if i >= 0 && s.people[i].Admin {
		return true
	}
	if i < 0 || !slices.Contains(p.Members, by) {
		return false
	}
	a := p.SecretAccess[envID]
	return granted(a.Edit, s.people[i]) || !edit && granted(a.View, s.people[i])
}

// mayGrant reports whether the person decides who may see and change the
// secrets of a project's environments: the one who created the project, and
// an administrator, who is also the one to turn to when the creator is gone.
func (s *Store) mayGrant(p *Project, by string) bool {
	if by == "" || by == p.Creator {
		return true
	}
	i := slices.IndexFunc(s.people, func(x Person) bool { return x.Name == by })
	return i >= 0 && s.people[i].Admin
}

// SetCreator records who created a project, when nobody is recorded yet.
func (s *Store) SetCreator(projectID, by string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, err := s.project(projectID); err == nil && p.Creator == "" && by != "" {
		p.Creator = by
		s.save()
	}
}

func (s *Store) secretsOf(projectID, envID, by string, edit bool) (*Project, error) {
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	if _, err := p.environment(envID); err != nil {
		return nil, err
	}
	if s.Vault == nil {
		return nil, fmt.Errorf("This server has no vault to keep secrets in: %w", ErrInvalid)
	}
	if !s.maySecrets(p, envID, by, edit) {
		what := "see"
		if edit {
			what = "change"
		}
		return nil, fmt.Errorf("You may not %s the secrets of this environment. Whoever created the project decides who may: %w", what, ErrForbidden)
	}
	return p, nil
}

// Secrets returns the secrets of an environment for someone who may see
// them. what says why they are read: vault.Viewed or vault.Fetched.
func (s *Store) Secrets(projectID, envID, by, what string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.secretsOf(projectID, envID, by, false); err != nil {
		return nil, err
	}
	return s.Vault.Get(projectID, envID, by, what)
}

// SetSecrets replaces the secrets of an environment, for someone who may
// change them.
func (s *Store) SetSecrets(projectID, envID, by string, values map[string]string) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.secretsOf(projectID, envID, by, true)
	if err != nil {
		return ProjectView{}, err
	}
	if len(values) > secretsMost {
		return ProjectView{}, fmt.Errorf("An environment can have %d secrets at the most: %w", secretsMost, ErrInvalid)
	}
	for name, value := range values {
		if !secretName.MatchString(name) {
			return ProjectView{}, fmt.Errorf("%q cannot be the name of a secret. Use letters, digits and underscores, and do not start with a digit: %w", name, ErrInvalid)
		}
		if len(value) > secretLongest {
			return ProjectView{}, fmt.Errorf("The value of %s is too long: %w", name, ErrInvalid)
		}
	}
	var gone []string
	for _, name := range s.Vault.Names(projectID, envID) {
		if _, kept := values[name]; !kept {
			gone = append(gone, name)
		}
	}
	if _, err := s.Vault.Set(projectID, envID, by, values); err != nil {
		return ProjectView{}, err
	}
	if p.SecretVersions == nil {
		p.SecretVersions = map[string]int{}
	}
	p.SecretVersions[envID] = s.Vault.Version(projectID, envID)
	s.save()
	// A copy that was asked for where there can be none is left out.
	if p.SecretAccess[envID].GitHub && s.CopiesSecrets() {
		if err := s.copySecrets(p, envID, by, gone); err != nil {
			return ProjectView{}, fmt.Errorf("The secrets are saved, but GitHub did not take its copy. Save again to retry. %v", err)
		}
	}
	return p.view(), nil
}

// SetSecretAccess says who may see and who may change the secrets of an
// environment. Only whoever created the project, or an administrator, does.
func (s *Store) SetSecretAccess(projectID, envID, by string, a SecretAccess) (ProjectView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, err
	}
	if _, err := p.environment(envID); err != nil {
		return ProjectView{}, err
	}
	if !s.mayGrant(p, by) {
		return ProjectView{}, fmt.Errorf("Only whoever created the project, or an administrator, decides who may see its secrets: %w", ErrForbidden)
	}
	clean := func(grants []Grant) ([]Grant, error) {
		out := []Grant{}
		for _, g := range grants {
			switch {
			case g.User != "" && g.Role == "":
				if !slices.Contains(p.Members, g.User) {
					return nil, fmt.Errorf("%s has no access to the project: %w", g.User, ErrInvalid)
				}
			case g.Role != "" && g.User == "":
				if !slices.Contains(Roles, g.Role) {
					return nil, fmt.Errorf("role %q: %w", g.Role, ErrInvalid)
				}
			default:
				return nil, fmt.Errorf("Access is given to a role or to a person: %w", ErrInvalid)
			}
			if !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
		return out, nil
	}
	if a.View, err = clean(a.View); err != nil {
		return ProjectView{}, err
	}
	if a.Edit, err = clean(a.Edit); err != nil {
		return ProjectView{}, err
	}
	if p.SecretAccess == nil {
		p.SecretAccess = map[string]SecretAccess{}
	}
	// Turned on, GitHub gets what there is right away.
	if a.GitHub && !p.SecretAccess[envID].GitHub {
		if s.Vault == nil {
			return ProjectView{}, fmt.Errorf("This server has no vault to keep secrets in: %w", ErrInvalid)
		}
		if err := s.copySecrets(p, envID, by, nil); err != nil {
			if errors.Is(err, ErrInvalid) {
				return ProjectView{}, err
			}
			return ProjectView{}, fmt.Errorf("GitHub did not take a copy, so nothing was changed. Save again to retry. %v", err)
		}
	}
	p.SecretAccess[envID] = a
	s.save()
	return p.view(), nil
}

// SecretLog returns the latest things that happened to the secrets of an
// environment, for whoever decides who may see them.
func (s *Store) SecretLog(projectID, envID, by string) ([]vault.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	if s.Vault == nil || !s.mayGrant(p, by) {
		return []vault.Entry{}, nil
	}
	return s.Vault.Log(projectID, envID, 30), nil
}

// forgetSecrets drops what is kept about the secrets of an environment that
// is gone. It is called with the lock held.
func (s *Store) forgetSecrets(p *Project, envID string) {
	delete(p.SecretAccess, envID)
	delete(p.SecretVersions, envID)
	if s.Vault != nil {
		s.Vault.Remove(p.ID, envID)
	}
}

// What a value can hold and still be written without quotes.
var bare = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]*$`)

// EnvFile writes secrets as a .env file, sorted by name.
func EnvFile(values map[string]string) string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		value := values[name]
		switch {
		case bare.MatchString(value):
		case !strings.ContainsAny(value, "'\n\r"):
			// Single quotes keep everything as it is, a $ included.
			value = "'" + value + "'"
		default:
			value = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "\n", `\n`, "\r", `\r`).Replace(value) + `"`
		}
		b.WriteString(name + "=" + value + "\n")
	}
	return b.String()
}
