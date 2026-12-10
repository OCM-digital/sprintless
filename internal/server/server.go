// Package server serves the website and its API.
package server

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/backup"
	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/vault"
	"github.com/OCM-digital/sprintless/internal/netlify"
	"github.com/OCM-digital/sprintless/internal/review"
	"github.com/OCM-digital/sprintless/web"
)

//go:embed install.sh
var installScript string

// What `uname -m` prints for the processors Go calls by another name.
var unameMachine = map[string]string{"amd64": "x86_64", "arm64": "aarch64"}

// Added to the options the Claude client is made with. Tests point it at a
// server of their own.
var claudeOptions []option.RequestOption

// plainDraft describes a change without Claude: what its first issue says
// under the title, or else the titles of the issues it covers.
func plainDraft(features []model.Feature) string {
	if len(features) == 1 {
		about, _, _ := strings.Cut(strings.TrimSpace(features[0].Body), "\n\n")
		return strings.TrimSpace(about)
	}
	titles := make([]string, len(features))
	for i, f := range features {
		titles[i] = f.Ref + " " + f.Title
	}
	return "Covers " + strings.Join(titles, ", ") + "."
}

// New returns the HTTP handler for the website and the API. With a login,
// people sign in before they can use it; without one, anyone can.
func New(store *model.Store, login *Login, backups *backup.Keeper) http.Handler {
	mux := http.NewServeMux()

	// may reports whether whoever sent the request has one of the roles, and
	// says no for them when they do not. With no roles named, only an
	// administrator may. On a server nobody signs in to, anyone may anything.
	may := func(w http.ResponseWriter, r *http.Request, roles ...string) bool {
		if login == nil {
			return true
		}
		if p, _ := store.Person(user(r)); p.May(roles...) {
			return true
		}
		what := "Only an administrator can do that."
		if len(roles) > 0 {
			what = "Your roles do not allow that. An administrator hands them out."
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": what})
		return false
	}

	// Who you are, and whether this server asks.
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		me := struct {
			Login bool     `json:"login"` // people sign in on this server
			Org   string   `json:"org,omitempty"`
			Name  string   `json:"name,omitempty"`
			Admin bool     `json:"admin"`
			Roles []string `json:"roles"`
		}{Roles: []string{}}
		if login == nil {
			me.Admin = true
		} else {
			me.Login, me.Org = true, login.Org
			if name, _, ok := login.who(r); ok && store.InOrganization(name) {
				if p, known := store.Person(name); known {
					me.Name, me.Admin = p.Name, p.Admin
					me.Roles = append(me.Roles, p.Roles...)
				}
			}
		}
		writeJSON(w, http.StatusOK, me)
	})

	// What a project can be made of: the organization's repositories that are
	// not projects yet, and the templates a new one can be started from.
	mux.HandleFunc("GET /api/repositories", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		available, templates := store.Repositories()
		writeJSON(w, http.StatusOK, map[string]any{"available": available, "templates": templates})
	})

	// Add a project: a repository that is there already, or with a template
	// a new one made from it.
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name     string `json:"name"`
			Template string `json:"template"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		v, err := store.AddProject(body.Name, body.Template)
		if err == nil {
			// Whoever adds a project decides who may see its secrets.
			store.SetCreator(v.ID, user(r))
			v.Creator = user(r)
		}
		reply(w)(v, err)
	})

	// An administrator decides what a person may do.
	mux.HandleFunc("PUT /api/people/{person}/roles", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Roles []string `json:"roles"`
			Admin bool     `json:"admin"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		people, err := store.SetRoles(r.PathValue("person"), body.Roles, body.Admin)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, people)
	})

	// What an administrator sets for the whole server. The key itself is
	// never sent back, only whether there is one and how it ends.
	settings := func(w http.ResponseWriter) {
		key := store.AnthropicKey()
		ending := ""
		if len(key) > 8 {
			ending = key[len(key)-4:]
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"anthropicKey": map[string]any{"set": key != "", "ending": ending},
			"netlify":      store.NetlifyAccounts(),
		})
	}
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		if may(w, r) {
			settings(w)
		}
	})
	mux.HandleFunc("PUT /api/settings/anthropic-key", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Key string `json:"key"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		store.SetAnthropicKey(body.Key)
		settings(w)
	})

	// An administrator adds an account on Netlify, with a token Sprintless
	// acts there with, and takes one away again.
	mux.HandleFunc("POST /api/settings/netlify", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name  string `json:"name"`
			Token string `json:"token"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.AddNetlify(body.Name, body.Token); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})
	mux.HandleFunc("DELETE /api/settings/netlify/{account}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		if err := store.RemoveNetlify(r.PathValue("account")); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})

	// The domains in an account that sites of their own may get an address
	// under: an administrator adds them one by one.
	mux.HandleFunc("POST /api/settings/netlify/{account}/domains", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Domain string `json:"domain"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.AddNetlifyDomain(r.PathValue("account"), body.Domain); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})
	mux.HandleFunc("DELETE /api/settings/netlify/{account}/domains/{domain}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		if err := store.RemoveNetlifyDomain(r.PathValue("account"), r.PathValue("domain")); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})

	// The backups of the organization's repositories: which there are, how
	// long they are kept, making one now and fetching one. Only for an
	// administrator. Without real repositories there are none.
	backedUp := func(w http.ResponseWriter) {
		out := struct {
			Enabled bool `json:"enabled"`
			Keep    int  `json:"keep"` // how many days they are kept
			backup.Status
		}{Keep: store.BackupDays()}
		if out.Keep == 0 {
			out.Keep = backup.DefaultDays
		}
		if out.Status.Days = []backup.Day{}; backups != nil {
			out.Enabled, out.Status = true, backups.Status()
		}
		writeJSON(w, http.StatusOK, out)
	}
	mux.HandleFunc("GET /api/backups", func(w http.ResponseWriter, r *http.Request) {
		if may(w, r) {
			backedUp(w)
		}
	})
	mux.HandleFunc("PUT /api/backups/days", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Days int `json:"days"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.SetBackupDays(body.Days); err != nil {
			writeError(w, err)
			return
		}
		if backups != nil {
			backups.Prune(time.Now())
		}
		backedUp(w)
	})
	mux.HandleFunc("POST /api/backups", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		if backups == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Made-up projects have no repositories to back up."})
			return
		}
		if err := backups.Start(); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		backedUp(w)
	})
	// One repository of a day, as backups/2026-12-10/webshop.zip, or the
	// whole day as backups/2026-12-10.zip.
	mux.HandleFunc("GET /api/backups/{date}/{file}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		name, isZip := strings.CutSuffix(r.PathValue("file"), ".zip")
		if backups == nil || !isZip {
			http.NotFound(w, r)
			return
		}
		path, ok := backups.File(r.PathValue("date"), name)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.zip"`, name, r.PathValue("date")))
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("GET /api/backups/{file}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		date, isZip := strings.CutSuffix(r.PathValue("file"), ".zip")
		if backups == nil || !isZip {
			http.NotFound(w, r)
			return
		}
		if _, ok := backups.Day(date); !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="backup-%s.zip"`, date))
		if err := backups.WriteDay(w, date); err != nil {
			log.Printf("The backup of %s could not be sent: %v", date, err)
		}
	})

	// What a subsite can be put on: the accounts on Netlify, by name only,
	// and the sites in one, with whether each is ready to host subsites.
	mux.HandleFunc("GET /api/netlify", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		accounts := store.NetlifyAccounts()
		for i := range accounts {
			accounts[i].Ending = ""
		}
		writeJSON(w, http.StatusOK, accounts)
	})
	mux.HandleFunc("GET /api/netlify/{account}/sites", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		sites, err := store.HostSites(r.PathValue("account"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sites)
	})

	// The domains a site of its own on Netlify can get an address under.
	mux.HandleFunc("GET /api/netlify/{account}/domains", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		domains, err := store.HostDomains(r.PathValue("account"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, domains)
	})

	// What a site on Netlify needs to host subsites: an edge function, put
	// in its repository once.
	mux.HandleFunc("GET /netlify/sprintless-subsites.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="sprintless-subsites.js"`)
		w.Write(netlify.EdgeFunction)
	})

	// A project is only shown to people with access to its repository.
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		projects := store.Projects()
		if name := user(r); name != "" {
			projects = slices.DeleteFunc(projects, func(p model.ProjectView) bool { return !slices.Contains(p.Members, name) })
		}
		writeJSON(w, http.StatusOK, projects)
	})

	// Move a requirement to a gate, or out of the pipeline with an empty
	// gateId. In a gate it also needs the runner it is met on.
	mux.HandleFunc("POST /api/projects/{project}/move", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) {
			return
		}
		var body struct {
			RequirementID string `json:"requirementId"`
			GateID        string `json:"gateId"`
			RunsOn        string `json:"runsOn"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Move(r.PathValue("project"), body.RequirementID, body.GateID, body.RunsOn))
	})

	// Move an action to the runner that will carry it out.
	mux.HandleFunc("POST /api/projects/{project}/actions/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		var body struct {
			RunsOn string `json:"runsOn"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Place(r.PathValue("project"), r.PathValue("action"), body.RunsOn))
	})

	mux.HandleFunc("GET /api/people", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.People())
	})

	// Start a change: a name, a description and the features it covers.
	mux.HandleFunc("POST /api/projects/{project}/changes", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body model.Change
		if !readJSON(w, r, &body) {
			return
		}
		// Signed in, a change is always your own.
		if name := user(r); name != "" {
			body.Owner = name
		}
		reply(w)(store.Start(r.PathValue("project"), body))
	})

	// What a change that covers some requirements could be called, and how it
	// could be described. Claude writes it where there is a key; without one,
	// and when Claude cannot be asked, it is put together from the issues.
	mux.HandleFunc("POST /api/projects/{project}/changes/draft", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Features []string `json:"features"`
		}
		if !may(w, r, model.RoleDeveloper) || !readJSON(w, r, &body) {
			return
		}
		features, err := store.Features(r.PathValue("project"), body.Features)
		if err != nil {
			writeError(w, err)
			return
		}
		if len(features) == 0 {
			writeError(w, fmt.Errorf("A draft needs a requirement to go by: %w", model.ErrInvalid))
			return
		}
		out := map[string]any{"name": features[0].Title, "about": plainDraft(features), "by": ""}
		if key := store.AnthropicKey(); key != "" {
			draft, err := review.DraftChange(r.Context(), key, features, claudeOptions...)
			switch {
			case err != nil:
				out["note"] = "Claude could not be asked: " + err.Error()
			case draft.Name != "":
				out["name"], out["about"], out["by"] = draft.Name, draft.About, "Claude"
			}
		}
		writeJSON(w, http.StatusOK, out)
	})

	// What the template a project was started from has changed since, and
	// starting a change that brings it over.
	mux.HandleFunc("GET /api/projects/{project}/template-update", func(w http.ResponseWriter, r *http.Request) {
		update, err := store.TemplateUpdate(r.PathValue("project"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, update)
	})
	mux.HandleFunc("POST /api/projects/{project}/template-update", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			Owner string `json:"owner"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if name := user(r); name != "" {
			body.Owner = name
		}
		reply(w)(store.TakeTemplateUpdate(r.PathValue("project"), body.Owner))
	})

	// Switch a developer's machine to another of their changes.
	mux.HandleFunc("POST /api/projects/{project}/checkouts", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			Machine string `json:"machine"`
			ItemID  string `json:"itemId"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Checkout(r.PathValue("project"), body.Machine, body.ItemID))
	})

	// A person approves an item at the gate it is waiting at.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/approvals", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			RequirementID string `json:"requirementId"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		// Whether this person may give it depends on the approval: it names
		// a role or a person, and the store holds them to it.
		reply(w)(store.Approve(r.PathValue("project"), r.PathValue("item"), body.RequirementID, user(r)))
	})

	// Add an environment at the end of the pipeline, behind a gate of its own.
	mux.HandleFunc("POST /api/projects/{project}/environments", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		var body model.Environment
		if !readJSON(w, r, &body) {
			return
		}
		body.By = user(r)
		reply(w)(store.AddEnvironment(r.PathValue("project"), body))
	})

	// Take an environment that was added out of the pipeline again.
	// Change what an environment is called and where it can be seen.
	mux.HandleFunc("PATCH /api/projects/{project}/environments/{environment}", func(w http.ResponseWriter, r *http.Request) {
		var body model.Environment
		if !may(w, r, model.RoleDevOps) || !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.UpdateEnvironment(r.PathValue("project"), r.PathValue("environment"), body))
	})
	mux.HandleFunc("DELETE /api/projects/{project}/environments/{environment}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		reply(w)(store.RemoveEnvironment(r.PathValue("project"), r.PathValue("environment")))
	})

	// Change who gives an approval: a role, or one person.
	mux.HandleFunc("PUT /api/projects/{project}/requirements/{requirement}/approver", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		var body struct {
			Role string `json:"role"`
			User string `json:"user"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetApprover(r.PathValue("project"), r.PathValue("requirement"), body.Role, body.User))
	})

	// Create a test, an AI review or an approval, outside the pipeline.
	mux.HandleFunc("POST /api/projects/{project}/requirements", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		var body struct {
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			Detail   string `json:"detail"`
			Duration string `json:"duration"`
			Role     string `json:"role"`
			User     string `json:"user"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Add(r.PathValue("project"), model.Requirement{
			Kind: body.Kind, Name: body.Name, Detail: body.Detail, Duration: body.Duration, Role: body.Role, User: body.User,
		}))
	})

	// The secrets of an environment, for those who may see them, and for
	// whoever decides that: what has happened to them lately.
	mux.HandleFunc("GET /api/projects/{project}/environments/{environment}/secrets", func(w http.ResponseWriter, r *http.Request) {
		project, env := r.PathValue("project"), r.PathValue("environment")
		values, err := store.Secrets(project, env, user(r), vault.Viewed)
		if err != nil {
			writeError(w, err)
			return
		}
		log, err := store.SecretLog(project, env, user(r))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"values": values, "log": log})
	})
	mux.HandleFunc("PUT /api/projects/{project}/environments/{environment}/secrets", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Values map[string]string `json:"values"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetSecrets(r.PathValue("project"), r.PathValue("environment"), user(r), body.Values))
	})
	// The same secrets as a .env file. The sprintless tool on a developer's
	// machine fetches the one for local development.
	mux.HandleFunc("GET /api/projects/{project}/environments/{environment}/env", func(w http.ResponseWriter, r *http.Request) {
		what := vault.Viewed
		if r.URL.Query().Get("for") == "machine" {
			what = vault.Fetched
		}
		values, err := store.Secrets(r.PathValue("project"), r.PathValue("environment"), user(r), what)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(model.EnvFile(values)))
	})
	// Who may see and change the secrets of an environment.
	mux.HandleFunc("PUT /api/projects/{project}/environments/{environment}/secret-access", func(w http.ResponseWriter, r *http.Request) {
		var body model.SecretAccess
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetSecretAccess(r.PathValue("project"), r.PathValue("environment"), user(r), body))
	})

	// What Sprintless knows how to test: the technologies, and the tests it
	// comes with for each and for any project.
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"techs": model.Techs, "tests": model.Catalog})
	})

	// Say what a project is made of.
	mux.HandleFunc("PUT /api/projects/{project}/tech", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) {
			return
		}
		var body struct {
			Tech []string `json:"tech"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetTech(r.PathValue("project"), body.Tech))
	})

	// Give a project one of the tests Sprintless comes with.
	mux.HandleFunc("POST /api/projects/{project}/catalog", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) {
			return
		}
		var body struct {
			ID string `json:"id"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.AddFromCatalog(r.PathValue("project"), body.ID))
	})

	mux.HandleFunc("DELETE /api/projects/{project}/requirements/{requirement}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		reply(w)(store.Delete(r.PathValue("project"), r.PathValue("requirement")))
	})

	// What a requirement can be given: assignees, labels, types and priorities.
	mux.HandleFunc("GET /api/projects/{project}/issue-options", func(w http.ResponseWriter, r *http.Request) {
		options, err := store.IssueOptions(r.PathValue("project"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, options)
	})

	// Write a requirement: an issue in the project's repository on GitHub.
	// Anyone who can see the project can, whatever their roles.
	mux.HandleFunc("POST /api/projects/{project}/issues", func(w http.ResponseWriter, r *http.Request) {
		var body model.NewIssue
		if !readJSON(w, r, &body) {
			return
		}
		body.By = user(r)
		reply(w)(store.CreateIssue(r.PathValue("project"), body))
	})

	// Change a requirement: its issue on GitHub. All of it is sent.
	mux.HandleFunc("PATCH /api/projects/{project}/issues/{issue}", func(w http.ResponseWriter, r *http.Request) {
		var body model.IssueEdit
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.UpdateIssue(r.PathValue("project"), r.PathValue("issue"), body))
	})

	// Put a requirement before or after another in the order they are to be done in.
	mux.HandleFunc("POST /api/projects/{project}/issues/{issue}/move", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Before string `json:"before"`
			After  string `json:"after"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.MoveIssue(r.PathValue("project"), r.PathValue("issue"), body.Before, body.After))
	})

	// What the sprintless tool needs to know about the server it talks to.
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		info := map[string]any{"demo": store.Demo}
		// Where repositories are fetched from can carry a password, so it is
		// only told to someone who is signed in.
		if store.Git != "" {
			if login == nil {
				info["git"] = store.Git
			} else if name, _, ok := login.who(r); ok && store.InOrganization(name) {
				info["git"] = store.Git
			}
		}
		writeJSON(w, http.StatusOK, info)
	})

	// The sprintless tool tells which machine it was connected on.
	mux.HandleFunc("POST /api/people/{person}/machines", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Machine string `json:"machine"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if name := user(r); name != "" && name != r.PathValue("person") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "You can only connect your own machines."})
			return
		}
		people, err := store.AddMachine(r.PathValue("person"), body.Machine)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, people)
	})

	// The developer opens a pull request for a change, as a draft or ready to merge.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/pull-request", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			Draft bool `json:"draft"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.OpenPullRequest(r.PathValue("project"), r.PathValue("item"), body.Draft))
	})

	// A draft pull request is marked ready to merge.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/ready", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		reply(w)(store.Ready(r.PathValue("project"), r.PathValue("item")))
	})

	// A runner reports how one requirement went for a change.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/results", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			RequirementID string `json:"requirementId"`
			Status        string `json:"status"`
			Summary       string `json:"summary"`
			Log           string `json:"log"`
			Commit        string `json:"commit"`
			Machine       string `json:"machine"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Report(r.PathValue("project"), r.PathValue("item"), body.RequirementID,
			model.Result{Status: body.Status, Summary: body.Summary, Log: body.Log, Commit: body.Commit, Machine: body.Machine, By: user(r)}))
	})

	// How a test went the latest times it ran, for anyone who can see the
	// project, and one of those runs with what it printed.
	mux.HandleFunc("GET /api/projects/{project}/requirements/{requirement}/runs", func(w http.ResponseWriter, r *http.Request) {
		runs, err := store.Runs(r.PathValue("project"), r.PathValue("requirement"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, runs)
	})
	mux.HandleFunc("GET /api/projects/{project}/runs/{run}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("run"))
		run, err := store.Run(r.PathValue("project"), id)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, run)
	})

	// A developer's machine reports what it has that the branch on GitHub lacks.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/sync", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			Unsynced string `json:"unsynced"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Sync(r.PathValue("project"), r.PathValue("item"), body.Unsynced))
	})

	// Installing the tool on a developer's machine is one line:
	// curl -fsSL https://this-server/install.sh | sh
	// The tool is this same binary, so the server hands out itself.
	mux.HandleFunc("GET /install.sh", func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		machine := unameMachine[runtime.GOARCH]
		if machine == "" {
			machine = runtime.GOARCH
		}
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		strings.NewReplacer("{{SERVER}}", scheme+"://"+r.Host, "{{MACHINE}}", machine).WriteString(w, installScript)
	})
	mux.HandleFunc("GET /download/sprintless", func(w http.ResponseWriter, r *http.Request) {
		path, err := os.Executable()
		if err != nil {
			http.Error(w, "the server cannot find its own program", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, path)
	})

	// The website is one page. A project has its own address, such as
	// /webshop/requirements, which the page itself reads; so anything that is
	// not a file of the website gets the page.
	//
	// A proxy or a browser may keep the script and the styles for hours, so
	// the page asks for them by what is in them: a new build is a new address.
	page, _ := fs.ReadFile(web.Files, "index.html")
	sum := sha256.New()
	for _, name := range []string{"app.js", "style.css"} {
		data, _ := fs.ReadFile(web.Files, name)
		sum.Write(data)
	}
	build := hex.EncodeToString(sum.Sum(nil))[:12]
	page = bytes.ReplaceAll(page, []byte(`"/app.js"`), []byte(`"/app.js?v=`+build+`"`))
	page = bytes.ReplaceAll(page, []byte(`"/style.css"`), []byte(`"/style.css?v=`+build+`"`))
	files := http.FileServerFS(web.Files)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if _, err := fs.Stat(web.Files, name); err != nil || name == "" || name == "index.html" {
			// The page itself is always fetched anew.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(page)
			return
		}
		files.ServeHTTP(w, r)
	})
	if login == nil {
		return mux
	}
	login.routes(mux, store)
	return login.guard(store, mux)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// Room for what a test printed, which is the largest thing sent.
	r.Body = http.MaxBytesReader(w, r.Body, 1<<18)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the request body is not valid JSON"})
		return false
	}
	return true
}

// reply writes a store result: the updated project, or the error.
func reply(w http.ResponseWriter) func(model.ProjectView, error) {
	return func(v model.ProjectView, err error) {
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

// writeError writes an error. The message is shown to the user, without the
// error's kind on the end.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrNotFound.Error())})
	case errors.Is(err, model.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrForbidden.Error())})
	case errors.Is(err, model.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrInvalid.Error())})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
