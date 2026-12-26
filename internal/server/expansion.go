package server

import (
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Expansion machines: development environments on machines of their own,
// which an administrator has Sprintless make at Hetzner, each for one
// developer and one project. See model.Expansion.

//go:embed expansion.sh
var expansionScript string

// What may stand in the script a machine runs as root: a name, an address
// or a token, and nothing a shell would read as more than that.
var scriptSafe = regexp.MustCompile(`^[A-Za-z0-9._:/@=-]*$`)

// ExpansionScript returns what an expansion machine runs when it first
// starts. server is the address it reaches this server at; token says to
// the server that the tool on it acts as the person, and is empty on a
// server nobody signs in to.
func ExpansionScript(server, machine, person, project, token, git string) (string, error) {
	as := ""
	if token == "" {
		as = person
	}
	values := map[string]string{"{{SERVER}}": server, "{{MACHINE}}": machine, "{{PERSON}}": person, "{{PROJECT}}": project, "{{TOKEN}}": token, "{{AS}}": as, "{{GIT}}": git}
	var pairs []string
	for mark, value := range values {
		if !scriptSafe.MatchString(value) {
			return "", fmt.Errorf("%q cannot be written in the script a machine is set up with: %w", value, model.ErrInvalid)
		}
		pairs = append(pairs, mark, value)
	}
	return strings.NewReplacer(pairs...).Replace(expansionScript), nil
}

// expansionProblem says why this server cannot make machines, or nothing
// when it can.
func (c *coderServer) expansionProblem() string {
	switch {
	case c.store.Cloud == nil:
		return "This server has made-up projects, which need no machines."
	case !strings.HasPrefix(c.opts.Address, "https://"):
		return "A machine at Hetzner has to reach this server over HTTPS. Whoever runs the server sets SPRINTLESS_URL to the address people reach it at."
	}
	return ""
}

func (c *coderServer) expansionRoutes(mux *http.ServeMux, may func(http.ResponseWriter, *http.Request, ...string) bool) {
	// Everything about them is an administrator's: a machine costs money
	// for as long as it is there.
	state := func(w http.ResponseWriter) {
		set, ending := c.store.Hetzner()
		writeJSON(w, http.StatusOK, map[string]any{
			"problem":  c.expansionProblem(),
			"token":    map[string]any{"set": set, "ending": ending},
			"machines": c.store.Expansions(),
		})
	}
	mux.HandleFunc("GET /api/expansion", func(w http.ResponseWriter, r *http.Request) {
		if may(w, r) {
			state(w)
		}
	})
	// The token machines are made with. Empty takes it away.
	mux.HandleFunc("PUT /api/expansion/token", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Token string `json:"token"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := c.store.SetHetzner(body.Token); err != nil {
			writeError(w, err)
			return
		}
		state(w)
	})
	// What a machine can be made as: the sizes, with what they cost, and the places.
	mux.HandleFunc("GET /api/expansion/offers", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		offers, err := c.store.ExpansionOffers()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, offers)
	})
	mux.HandleFunc("POST /api/expansion/machines", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Project string `json:"project"`
			Person  string `json:"person"`
			Size    string `json:"size"`
			Place   string `json:"place"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if problem := c.expansionProblem(); problem != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": problem})
			return
		}
		script := func(machine string) (string, error) {
			token := ""
			if c.login != nil {
				token = c.login.sign("machine", body.Person, time.Now().Add(machineLasts))
			}
			return ExpansionScript(strings.TrimRight(c.opts.Address, "/"), machine, body.Person, body.Project, token, c.expansionGit())
		}
		if _, err := c.store.AddExpansion(user(r), body.Project, body.Person, body.Size, body.Place, c.expansionOrg(), script); err != nil {
			writeError(w, err)
			return
		}
		state(w)
	})
	mux.HandleFunc("DELETE /api/expansion/machines/{machine}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		if err := c.store.RemoveExpansion(r.PathValue("machine")); err != nil {
			if errors.Is(err, model.ErrNotFound) {
				writeError(w, err)
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrInvalid.Error())})
			return
		}
		state(w)
	})
}

// expansionGit is what the tool on a machine puts before owner/name.git to
// fetch a repository: GitHub over HTTPS, let in by this server, unless the
// server's own development environments are told otherwise.
func (c *coderServer) expansionGit() string {
	if c.opts.Boxes != nil && c.opts.Boxes.Git != "" {
		return c.opts.Boxes.Git
	}
	return "https://github.com/"
}

// expansionOrg is whose server this is, which the machines and their
// firewall are marked with at Hetzner.
func (c *coderServer) expansionOrg() string {
	if c.opts.Boxes != nil && c.opts.Boxes.Org != "" {
		return c.opts.Boxes.Org
	}
	return "sprintless"
}
