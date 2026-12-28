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
	"github.com/OCM-digital/sprintless/internal/netlify"
	"github.com/OCM-digital/sprintless/internal/offsite"
	"github.com/OCM-digital/sprintless/internal/review"
	"github.com/OCM-digital/sprintless/internal/vault"
	"github.com/OCM-digital/sprintless/web"
)

//go:embed install.sh
var installScript string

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
	return NewWith(store, login, backups, Options{})
}

// NewWith is New for a server that has more than the projects: see Options.
func NewWith(store *model.Store, login *Login, backups *backup.Keeper, opts Options) http.Handler {
	mux := http.NewServeMux()
	code := newCoder(store, login, opts)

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

	// Requirements taken in through a dialogue with Claude, on the website
	// and through the widget another website shows.
	taking := newIntake(store, login)
	taking.routes(mux, login, may)

	// Who you are, and whether this server asks.
	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		me := struct {
			Login bool     `json:"login"` // people sign in on this server
			Org   string   `json:"org,omitempty"`
			Name  string   `json:"name,omitempty"`
			Admin bool     `json:"admin"`
			Roles []string `json:"roles"`
			// What a request for change is called everywhere, as an
			// administrator has named it.
			ChangeTerm string `json:"changeTerm"`
		}{Roles: []string{}, ChangeTerm: store.ChangeTerm()}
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
		writeJSON(w, http.StatusOK, map[string]any{"available": available, "templates": templates, "sprintlessTemplatesOnly": store.SprintlessTemplatesOnly()})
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

	// How many changes are shown running at a time.
	previewMax := func() int {
		if opts.Previews != nil {
			return opts.Previews.Limit()
		}
		if n := store.PreviewMax(); n > 0 {
			return n
		}
		return 4
	}
	// What an administrator sets for the whole server. The key itself is
	// never sent back, only whether there is one and how it ends.
	settings := func(w http.ResponseWriter) {
		key := store.AnthropicKey()
		ending := ""
		if len(key) > 8 {
			ending = key[len(key)-4:]
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"anthropicKey":            map[string]any{"set": key != "", "ending": ending},
			"netlify":                 store.NetlifyAccounts(),
			"changeTerm":              store.ChangeTerm(),
			"portal":                  store.PortalView(),
			"sprintlessTemplatesOnly": store.SprintlessTemplatesOnly(),
			"previews":                map[string]any{"max": previewMax(), "can": opts.Previews != nil && opts.Previews.Boxes.Available()},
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

	// An administrator names what a request for change is called everywhere.
	mux.HandleFunc("PUT /api/settings/change-term", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Term string `json:"term"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.SetChangeTerm(body.Term); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})

	// An administrator says how many changes are shown running at a time.
	mux.HandleFunc("PUT /api/settings/preview-max", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Max int `json:"max"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.SetPreviewMax(body.Max); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})

	// An administrator says whether a new project can only be started from a
	// template made for Sprintless.
	mux.HandleFunc("PUT /api/settings/sprintless-templates-only", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Only bool `json:"only"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		store.SetSprintlessTemplatesOnly(body.Only)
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

	// The domains in an account on Netlify, and which of them sites of their
	// own may get an address under: an administrator switches them on one by
	// one, or all of them at once.
	mux.HandleFunc("GET /api/settings/netlify/{account}/domains", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		domains, err := store.NetlifyDomains(r.PathValue("account"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, domains)
	})
	mux.HandleFunc("PUT /api/settings/netlify/{account}/domains/{domain}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Allowed bool `json:"allowed"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.SetNetlifyDomain(r.PathValue("account"), r.PathValue("domain"), body.Allowed); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})
	mux.HandleFunc("PUT /api/settings/netlify/{account}/all-domains", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			All bool `json:"all"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if err := store.SetNetlifyAllDomains(r.PathValue("account"), body.All); err != nil {
			writeError(w, err)
			return
		}
		settings(w)
	})

	// The backups of the organization's repositories: which there are, how
	// long they are kept, making one now and fetching one. Only for an
	// administrator. Without real repositories there are none.
	backedUpWith := func(w http.ResponseWriter, passphrase string) {
		out := struct {
			Enabled bool `json:"enabled"`
			Keep    int  `json:"keep"` // how many days they are kept
			backup.Status
			Offsite *offsite.Status        `json:"offsite,omitempty"`
			Setup   *model.SetupBackupView `json:"setup,omitempty"`
			// The passphrase, the one time it is told: when it was just made.
			Passphrase string `json:"passphrase,omitempty"`
		}{Keep: store.BackupDays()}
		if out.Keep == 0 {
			out.Keep = backup.DefaultDays
		}
		if out.Status.Days = []backup.Day{}; backups != nil {
			out.Enabled, out.Status = true, backups.Status()
		}
		// The server's own setup, kept in an object store once an
		// administrator has said which.
		if opts.Offsite != nil {
			status, settings := opts.Offsite.Status(), store.SetupBackupSettings()
			out.Offsite, out.Setup, out.Passphrase = &status, &settings, passphrase
		}
		writeJSON(w, http.StatusOK, out)
	}
	backedUp := func(w http.ResponseWriter) { backedUpWith(w, "") }
	noSetup := func(w http.ResponseWriter) bool {
		if opts.Offsite == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Made-up projects have no setup to back up."})
		}
		return opts.Offsite == nil
	}
	// Where the setup is backed up to. Saved, a backup is made right away,
	// so what is wrong with it shows now and not the day it is needed. The
	// passphrase is made here and told this once.
	mux.HandleFunc("PUT /api/backups/setup", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Endpoint  string   `json:"endpoint"`
			Region    string   `json:"region"`
			Bucket    string   `json:"bucket"`
			AccessKey string   `json:"accessKey"`
			SecretKey string   `json:"secretKey"`
			Days      int      `json:"days"`
			Files     []string `json:"files"`
		}
		if !may(w, r) || !readJSON(w, r, &body) || noSetup(w) {
			return
		}
		passphrase, err := store.SetSetupBackup(model.SetupBackup{Endpoint: body.Endpoint, Region: body.Region, Bucket: body.Bucket,
			AccessKey: body.AccessKey, SecretKey: body.SecretKey, Days: body.Days, Files: body.Files})
		if err != nil {
			writeError(w, err)
			return
		}
		if store.SetupBackup().Ready() {
			opts.Offsite.Backup(true) // how it went is in the status
		}
		backedUpWith(w, passphrase)
	})
	mux.HandleFunc("POST /api/backups/setup/passphrase", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) || noSetup(w) {
			return
		}
		passphrase, err := store.NewSetupPassphrase()
		if err != nil {
			writeError(w, err)
			return
		}
		opts.Offsite.Backup(true)
		backedUpWith(w, passphrase)
	})
	mux.HandleFunc("POST /api/backups/setup", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) || noSetup(w) {
			return
		}
		if _, err := opts.Offsite.Backup(true); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "The server's setup could not be backed up: " + err.Error()})
			return
		}
		backedUp(w)
	})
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

	// One site as it is right now, and making one ready to host subsites:
	// the file it needs is committed to its repository in the organization.
	mux.HandleFunc("GET /api/netlify/{account}/sites/{site}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		site, err := store.HostSite(r.PathValue("account"), r.PathValue("site"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, site)
	})
	mux.HandleFunc("POST /api/netlify/{account}/sites/{site}/host-subsites", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		site, err := store.MakeHost(r.PathValue("account"), r.PathValue("site"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, site)
	})

	// The sites on Netlify that are built from a project's repository
	// already, for one of them to become an environment of it.
	mux.HandleFunc("GET /api/projects/{project}/netlify/{account}/sites", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		sites, err := store.ExistingSites(r.PathValue("project"), r.PathValue("account"))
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

	// Take a project out of Sprintless. Its repository is left exactly as
	// it is, so it can be added again.
	mux.HandleFunc("DELETE /api/projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		removeProject(w, store, r.PathValue("project"), model.RemoveOnly, user(r))
	})

	// Archive a project's repository on GitHub, and take the project out.
	mux.HandleFunc("POST /api/projects/{project}/archive", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r) {
			return
		}
		removeProject(w, store, r.PathValue("project"), model.RemoveArchive, user(r))
	})

	// Delete a project's repository on GitHub, and take the project out.
	// It cannot be undone, so the name is sent along, typed by whoever asks.
	mux.HandleFunc("POST /api/projects/{project}/delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if !may(w, r) || !readJSON(w, r, &body) {
			return
		}
		if body.Name != r.PathValue("project") {
			writeError(w, fmt.Errorf("Type the name of the project, %s, to delete it: %w", r.PathValue("project"), model.ErrInvalid))
			return
		}
		removeProject(w, store, r.PathValue("project"), model.RemoveDelete, user(r))
	})

	// A project is only shown to people with access to its repository.
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		projects := store.Projects()
		if name := user(r); name != "" {
			projects = slices.DeleteFunc(projects, func(p model.ProjectView) bool { return !slices.Contains(p.Members, name) })
		}
		writeJSON(w, http.StatusOK, projects)
	})

	// The start of each project's README, for the front page. Like the
	// projects themselves, only for people with access to the repository.
	mux.HandleFunc("GET /api/readmes", func(w http.ResponseWriter, r *http.Request) {
		ids := []string{}
		name := user(r)
		for _, p := range store.Projects() {
			if name == "" || slices.Contains(p.Members, name) {
				ids = append(ids, p.ID)
			}
		}
		writeJSON(w, http.StatusOK, store.Readmes(ids))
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

	compatibilityRoutes(mux, store, may)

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
		// No change is the machine working on none of them.
		if body.ItemID == "" {
			reply(w)(store.PutDown(r.PathValue("project"), body.Machine, user(r)))
			return
		}
		reply(w)(store.Checkout(r.PathValue("project"), body.Machine, body.ItemID, user(r)))
	})

	// Start or stop a project's local server on one of your machines, and
	// what the tool on the machine says about it.
	mux.HandleFunc("PUT /api/projects/{project}/dev-servers/{machine}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Run    bool   `json:"run"`
			Person string `json:"person"`
		}
		if !may(w, r, model.RoleDeveloper) || !readJSON(w, r, &body) {
			return
		}
		// Signed in, it is always your own machine.
		if name := user(r); name != "" {
			body.Person = name
		}
		reply(w)(store.SetDevServer(r.PathValue("project"), r.PathValue("machine"), body.Person, body.Run))
	})
	mux.HandleFunc("POST /api/projects/{project}/dev-servers/{machine}/state", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Person  string `json:"person"`
			Running bool   `json:"running"`
			Problem string `json:"problem"`
			Log     string `json:"log"`
			Port    int    `json:"port"`
			Holder  string `json:"holder"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if name := user(r); name != "" {
			body.Person = name
		}
		reply(w)(store.ReportDevServer(r.PathValue("project"), r.PathValue("machine"), body.Person, body.Running, body.Problem, body.Log, body.Port, body.Holder))
	})
	// Stop the program that is in the way of the local server, and start it again.
	mux.HandleFunc("POST /api/projects/{project}/dev-servers/{machine}/free", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Person string `json:"person"`
		}
		if !may(w, r, model.RoleDeveloper) || !readJSON(w, r, &body) {
			return
		}
		if name := user(r); name != "" {
			body.Person = name
		}
		reply(w)(store.FreeDevServerPort(r.PathValue("project"), r.PathValue("machine"), body.Person))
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

	// The branches an environment can be deployed from, and a new one, made
	// from the main branch.
	mux.HandleFunc("GET /api/projects/{project}/branches", func(w http.ResponseWriter, r *http.Request) {
		branches, err := store.Branches(r.PathValue("project"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, branches)
	})
	mux.HandleFunc("POST /api/projects/{project}/branches", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Name string `json:"name"`
		}
		if !may(w, r, model.RoleDevOps) || !readJSON(w, r, &body) {
			return
		}
		branches, err := store.CreateBranch(r.PathValue("project"), body.Name)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, branches)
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
	// Who can see an environment on Netlify: everyone, the people in the
	// account there, or nobody.
	mux.HandleFunc("PUT /api/projects/{project}/environments/{environment}/access", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Access string `json:"access"`
		}
		if !may(w, r, model.RoleDevOps) || !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetAccess(r.PathValue("project"), r.PathValue("environment"), body.Access))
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
			// An address of one's own to look at the change at. Empty,
			// it is looked at where Sprintless runs it.
			PreviewURL string `json:"previewUrl"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetApprover(r.PathValue("project"), r.PathValue("requirement"), body.Role, body.User, body.PreviewURL))
	})

	// Create a test, an AI review or an approval, outside the pipeline.
	mux.HandleFunc("POST /api/projects/{project}/requirements", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		var body struct {
			Kind       string `json:"kind"`
			Name       string `json:"name"`
			Detail     string `json:"detail"`
			Duration   string `json:"duration"`
			Role       string `json:"role"`
			User       string `json:"user"`
			PreviewURL string `json:"previewUrl"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Add(r.PathValue("project"), model.Requirement{
			Kind: body.Kind, Name: body.Name, Detail: body.Detail, Duration: body.Duration, Role: body.Role, User: body.User, PreviewURL: body.PreviewURL,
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
	// What has gone out to an environment: which changes, when, whose they
	// are and who let them through. The latest first.
	mux.HandleFunc("GET /api/projects/{project}/environments/{environment}/releases", func(w http.ResponseWriter, r *http.Request) {
		releases, err := store.Releases(r.PathValue("project"), r.PathValue("environment"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, releases)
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

	// Say what the project is there for: all of its purposes are sent. Like
	// a requirement, anyone who can see the project can.
	mux.HandleFunc("PUT /api/projects/{project}/purposes", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Purposes []model.Purpose `json:"purposes"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.SetPurposes(r.PathValue("project"), body.Purposes))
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
		// copiesSecrets says whether GitHub can be given a copy of secrets.
		info := map[string]any{"demo": store.Demo, "copiesSecrets": store.CopiesSecrets()}
		// What Sprintless Coder can do on this server: show local servers,
		// keep development environments, and ask Claude with a key of its own.
		info["coder"] = map[string]bool{
			"preview": opts.PreviewDomain != "", "server": code.hasDocker(), "claude": store.AnthropicKey() != "",
		}
		// Where the editor's own files are; empty when this build has none.
		if version := web.MonacoVersion(); version != "" {
			info["monaco"] = "/monaco/" + version + "/vs"
		}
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

	// A change in development is thrown away, with its branch on GitHub.
	mux.HandleFunc("DELETE /api/projects/{project}/items/{item}", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		reply(w)(store.DeleteChange(r.PathValue("project"), r.PathValue("item"), user(r)))
	})

	// A change that was submitted goes back to development, to be worked on
	// before it is submitted again.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/back", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		reply(w)(store.MoveBack(r.PathValue("project"), r.PathValue("item")))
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

	// Send what the main branch holds through the pipeline again, without a change.
	mux.HandleFunc("POST /api/projects/{project}/release-main", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDevOps) {
			return
		}
		by := user(r)
		if by == "" {
			by = r.URL.Query().Get("person")
		}
		reply(w)(store.ReleaseMain(r.PathValue("project"), by))
	})

	// Run a test again for a change.
	mux.HandleFunc("POST /api/projects/{project}/items/{item}/rerun", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper) {
			return
		}
		var body struct {
			RequirementID string `json:"requirementId"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Rerun(r.PathValue("project"), r.PathValue("item"), body.RequirementID, user(r)))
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
	// The runs that are kept of one change, across the tests it went through.
	mux.HandleFunc("GET /api/projects/{project}/items/{item}/runs", func(w http.ResponseWriter, r *http.Request) {
		runs, err := store.ItemRuns(r.PathValue("project"), r.PathValue("item"))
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
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		strings.NewReplacer("{{SERVER}}", scheme+"://"+r.Host).WriteString(w, installScript)
	})
	// The tool for the kind of machine asked for. A HEAD request tells, in
	// SumHeader, which build it is, for a machine to see if it has it.
	var tools shelf
	mux.HandleFunc("GET /download/sprintless", tools.serve)
	// A development environment on the server gets the same tool.
	if opts.Boxes != nil {
		opts.Boxes.Tool = func() (string, string, error) {
			t, err := tools.get(runtime.GOOS + "-" + runtime.GOARCH)
			return t.path, t.sum, err
		}
	}
	code.routes(mux, may)
	code.expansionRoutes(mux, may)
	// The editor Sprintless Coder is built on, Monaco, as it is packed in
	// web/monaco.zip. A new version has a new address, so it is kept for good.
	mux.Handle("GET /monaco/", http.StripPrefix("/monaco/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		files := web.Monaco()
		if files == nil {
			http.NotFound(w, r)
			return
		}
		_, rest, _ := strings.Cut(r.URL.Path, "/")
		r.URL.Path = "/" + rest
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.FileServerFS(files).ServeHTTP(w, r)
	})))

	// The website is one page. A project has its own address, such as
	// /webshop/requirements, which the page itself reads; so anything that is
	// not a file of the website gets the page.
	//
	// A proxy or a browser may keep the script and the styles for hours, so
	// the page asks for them by what is in them: a new build is a new address.
	//
	// When SPRINTLESS_WEB_DIR names a folder, as `make up` does, the website is
	// read from there on every request instead of from the binary, and the
	// page reloads itself when it or the server changes.
	files := fs.FS(web.Files)
	devDir := os.Getenv("SPRINTLESS_WEB_DIR")
	if devDir != "" {
		files = os.DirFS(devDir)
	}
	started := strconv.FormatInt(time.Now().UnixNano(), 36)
	render := func() ([]byte, string) {
		page, _ := fs.ReadFile(files, "index.html")
		sum := sha256.New()
		names := []string{"app.js", "coder.js", "intake.js", "style.css", "intake.css"}
		for _, name := range names {
			data, _ := fs.ReadFile(files, name)
			sum.Write(data)
		}
		build := hex.EncodeToString(sum.Sum(nil))[:12]
		for _, name := range names {
			page = bytes.ReplaceAll(page, []byte(`"/`+name+`"`), []byte(`"/`+name+`?v=`+build+`"`))
		}
		if devDir != "" {
			// What the page was built from, the page itself included, and
			// which run of the server it came from.
			sum.Write(page)
			sum.Write([]byte(started))
			build = hex.EncodeToString(sum.Sum(nil))[:12]
			page = bytes.Replace(page, []byte("</body>"), []byte(`<script>
// Reloads the page when the website or the server has changed. Only while working on Sprintless.
(() => {
  const build = "`+build+`";
  setInterval(async () => {
    try {
      const res = await fetch("/api/dev/build", { cache: "no-store" });
      if (res.ok && (await res.text()) !== build) location.reload();
    } catch {
      // The server is restarting.
    }
  }, 1000);
})();
</script>
</body>`), 1)
		}
		return page, build
	}
	page, _ := render()
	if devDir != "" {
		mux.HandleFunc("GET /api/dev/build", func(w http.ResponseWriter, r *http.Request) {
			_, build := render()
			w.Header().Set("Cache-Control", "no-store")
			w.Write([]byte(build))
		})
	}
	mux.HandleFunc("GET /widget", taking.widgetPage(files, devDir != ""))
	serveFiles := http.FileServerFS(files)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if _, err := fs.Stat(files, name); err != nil || name == "" || name == "index.html" {
			out := page
			if devDir != "" {
				out, _ = render()
			}
			// The page itself is always fetched anew.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(out)
			return
		}
		if devDir != "" {
			w.Header().Set("Cache-Control", "no-store")
		}
		serveFiles.ServeHTTP(w, r)
	})
	// What is asked for under the preview domain goes to a local server,
	// whoever asks: its name is what lets them in.
	if login == nil {
		return code.previewed(tooOld(mux))
	}
	login.routes(mux, store)
	return code.previewed(tooOld(login.guard(store, mux)))
}

// OldestTool is the oldest agent.Protocol the server works with.
const OldestTool = 1

// tooOld turns away a sprintless tool older than the server works with, and
// says so in a way it shows. A tool from before it said which it is asks as
// Go's own client does; a browser never does.
func tooOld(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			agent := r.UserAgent()
			old := strings.HasPrefix(agent, "Go-http-client/")
			if v, ok := strings.CutPrefix(agent, "sprintless/"); ok {
				n, _ := strconv.Atoi(strings.Fields(v + " ")[0])
				old = n < OldestTool
			}
			if old {
				writeJSON(w, http.StatusUpgradeRequired, map[string]string{"error": "This sprintless is older than the Sprintless server and cannot keep up with it. Quit it and run sprintless again: it updates itself when it starts."})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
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

// removeProject takes a project out of Sprintless and answers with nothing.
// Who did it is written down, as nothing else remembers the project.
func removeProject(w http.ResponseWriter, store *model.Store, id, how, by string) {
	if err := store.RemoveProject(id, how); err != nil {
		writeError(w, err)
		return
	}
	if by == "" {
		by = "someone on a server nobody signs in to"
	}
	log.Printf("The project %s was taken out of Sprintless by %s (%s)", id, by, how)
	w.WriteHeader(http.StatusNoContent)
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
