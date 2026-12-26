package model

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// An expansion machine is a development environment on a machine of its
// own, somewhere else than the Sprintless server: a virtual machine an
// administrator has Sprintless make at Hetzner, for one developer and one
// project. It is for a project that is too much for the server, or needs
// what the server's containers do not have, such as Docker.
//
// It is a machine like the developer's own: the sprintless tool on it dials
// the server, keeps the project's folder and runs its checks. Nothing on it
// listens for connections.

// Cloud is where expansion machines are made: Hetzner.
type Cloud interface {
	// Offers returns what a machine can be made as with the token: the
	// sizes and the places. It is also how a token is tried.
	Offers(token string) (CloudOffers, error)
	// Create makes a machine and starts it, and returns what the cloud
	// knows it by. The script is run on it once, as root, when it first starts.
	Create(token string, m CloudMachine) (int64, error)
	// State says how a machine is: one of the Cloud values below.
	State(token string, id int64) (string, error)
	// Remove takes a machine away, with everything on it. One that is gone
	// already is no error.
	Remove(token string, id int64) error
}

// How a machine in the cloud is.
const (
	CloudStarting = "starting" // being made, or starting
	CloudRunning  = "running"
	CloudOff      = "off"  // there, and not running
	CloudGone     = "gone" // the cloud has no such machine any more
)

// CloudOffers is what a machine can be made as.
type CloudOffers struct {
	Sizes  []CloudSize  `json:"sizes"`
	Places []CloudPlace `json:"places"`
}

// CloudSize is a kind of machine: how much it has, and what it costs.
type CloudSize struct {
	ID     string  `json:"id"`
	Cores  int     `json:"cores"`
	Memory float64 `json:"memory"` // in GB
	Disk   int     `json:"disk"`   // in GB
	// Monthly is what a month of it costs in each place it can be made in,
	// as the cloud says it, such as "7.6400" euros.
	Monthly map[string]string `json:"monthly"`
}

// CloudPlace is where a machine can be made.
type CloudPlace struct {
	ID   string `json:"id"`
	Name string `json:"name"` // the city and the country
}

// CloudMachine is a machine to make.
type CloudMachine struct {
	Name, Size, Place string
	// Script is what the machine runs once, as root, when it first starts.
	Script string
	// Org is whose Sprintless server makes it.
	Org string
}

// Expansion is an expansion machine an administrator has made.
type Expansion struct {
	// Machine is what it is called among the developer's machines.
	Machine string `json:"machine"`
	// Project is the one project it works on, and Person whose it is.
	Project string `json:"project"`
	Person  string `json:"person"`
	Size    string `json:"size"`
	Place   string `json:"place"`
	// CloudID is what Hetzner knows it by.
	CloudID int64     `json:"cloudId"`
	Made    time.Time `json:"made"`
	MadeBy  string    `json:"madeBy,omitempty"`
}

// ExpansionView is an expansion machine as it is shown: with how it is at
// Hetzner, and whether the sprintless tool on it has been heard from.
type ExpansionView struct {
	Expansion
	ProjectName string `json:"projectName"`
	State       string `json:"state"`
	Problem     string `json:"problem,omitempty"`
	Online      bool   `json:"online"`
}

// Hetzner reports whether an administrator has added a token for Hetzner,
// and how it ends. The token itself is never shown again.
func (s *Store) Hetzner() (set bool, ending string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.hetzner) > 8 {
		ending = s.hetzner[len(s.hetzner)-4:]
	}
	return s.hetzner != "", ending
}

// SetHetzner is an administrator giving the token machines are made with.
// It is tried first, so one that does not work is never kept. Empty takes
// the token away, which the machines that are there do not allow.
func (s *Store) SetHetzner(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	token = strings.TrimSpace(token)
	switch {
	case s.Cloud == nil:
		return fmt.Errorf("This server has made-up projects, which need no machines: %w", ErrInvalid)
	case token == "" && len(s.expansions) > 0:
		return fmt.Errorf("There are expansion machines made with this token. Remove them first, or they are left at Hetzner with nobody looking after them: %w", ErrInvalid)
	}
	if token != "" {
		if _, err := s.Cloud.Offers(token); err != nil {
			return fmt.Errorf("Hetzner does not take the token: %v: %w", err, ErrInvalid)
		}
	}
	s.hetzner = token
	s.save()
	return nil
}

// ExpansionOffers returns the sizes and places a machine can be made as.
func (s *Store) ExpansionOffers() (CloudOffers, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Cloud == nil || s.hetzner == "" {
		return CloudOffers{}, fmt.Errorf("An administrator has not added a token for Hetzner yet: %w", ErrInvalid)
	}
	return s.Cloud.Offers(s.hetzner)
}

// Expansions returns every expansion machine, with how each is right now.
func (s *Store) Expansions() []ExpansionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := []ExpansionView{}
	for _, e := range s.expansions {
		v := ExpansionView{Expansion: e, ProjectName: e.Project}
		if p, err := s.project(e.Project); err == nil {
			v.ProjectName = p.Name
		}
		v.Online = !s.heard[e.Machine].IsZero() && time.Since(s.heard[e.Machine]) < onlineFor
		if state, err := s.Cloud.State(s.hetzner, e.CloudID); err != nil {
			v.State, v.Problem = "unknown", err.Error()
		} else {
			v.State = state
		}
		views = append(views, v)
	}
	return views
}

// ExpansionOf returns the expansion machine with the name, if there is one.
func (s *Store) ExpansionOf(machine string) (Expansion, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.expansions, func(e Expansion) bool { return e.Machine == machine })
	if at < 0 {
		return Expansion{}, false
	}
	return s.expansions[at], true
}

// AddExpansion is an administrator having a machine made for a developer
// and a project. script returns what the machine runs when it first starts,
// given what it is called; it is what connects it to this server.
func (s *Store) AddExpansion(by, projectID, person, size, place, org string, script func(machine string) (string, error)) (Expansion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Cloud == nil || s.hetzner == "" {
		return Expansion{}, fmt.Errorf("An administrator has not added a token for Hetzner yet: %w", ErrInvalid)
	}
	p, err := s.project(projectID)
	if err != nil {
		return Expansion{}, err
	}
	at := slices.IndexFunc(s.people, func(x Person) bool { return x.Name == person })
	switch {
	case at < 0:
		return Expansion{}, fmt.Errorf("person %q: %w", person, ErrNotFound)
	case !slices.Contains(p.Members, person):
		return Expansion{}, fmt.Errorf("%s has no access to %s on GitHub, so a machine there would have nothing to fetch: %w", person, p.Name, ErrInvalid)
	case !s.people[at].May(RoleDeveloper):
		return Expansion{}, fmt.Errorf("%s is not a developer, and only a developer works on a machine: %w", person, ErrInvalid)
	case size == "" || place == "":
		return Expansion{}, fmt.Errorf("A machine needs a size and a place: %w", ErrInvalid)
	case slices.ContainsFunc(s.expansions, func(e Expansion) bool { return e.Project == projectID && e.Person == person }):
		return Expansion{}, fmt.Errorf("%s has an expansion machine for %s already: %w", person, p.Name, ErrInvalid)
	}
	// What the machine is called, at Hetzner and among the developer's
	// machines. A name somebody's own machine has is left to them.
	safe := func(text string) string {
		return strings.Trim(notBranchSafe.ReplaceAllString(strings.ToLower(text), "-"), "-")
	}
	base := "vm-" + safe(p.Name) + "-" + safe(person)
	name := base
	for n := 2; slices.ContainsFunc(s.people, func(x Person) bool { return slices.Contains(x.Machines, name) }); n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	text, err := script(name)
	if err != nil {
		return Expansion{}, err
	}
	id, err := s.Cloud.Create(s.hetzner, CloudMachine{Name: name, Size: size, Place: place, Script: text, Org: org})
	if err != nil {
		return Expansion{}, fmt.Errorf("Hetzner did not make the machine: %v: %w", err, ErrInvalid)
	}
	e := Expansion{Machine: name, Project: projectID, Person: person, Size: size, Place: place, CloudID: id, Made: time.Now().UTC().Truncate(time.Second), MadeBy: by}
	s.expansions = append(s.expansions, e)
	s.people[at].Machines = append(slices.Clone(s.people[at].Machines), name)
	s.save()
	return e, nil
}

// RemoveExpansion takes an expansion machine away, at Hetzner first: what
// is on it and not pushed is lost. When Hetzner refuses, the machine stays
// listed, so it is never left there with nobody knowing of it.
func (s *Store) RemoveExpansion(machine string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.expansions, func(e Expansion) bool { return e.Machine == machine })
	if at < 0 {
		return fmt.Errorf("expansion machine %q: %w", machine, ErrNotFound)
	}
	if s.Cloud == nil {
		return fmt.Errorf("This server cannot reach Hetzner: %w", ErrInvalid)
	}
	if err := s.Cloud.Remove(s.hetzner, s.expansions[at].CloudID); err != nil {
		return fmt.Errorf("Hetzner did not remove the machine, so it is still there and still costs: %v: %w", err, ErrInvalid)
	}
	for i, x := range s.people {
		s.people[i].Machines = slices.DeleteFunc(slices.Clone(x.Machines), func(m string) bool { return m == machine })
	}
	// Nothing is being worked on, or served, on a machine that is gone.
	for _, p := range s.projects {
		delete(p.Checkouts, machine)
		delete(p.DevServers, machine)
	}
	delete(s.heard, machine)
	s.expansions = slices.Delete(s.expansions, at, at+1)
	s.save()
	return nil
}
