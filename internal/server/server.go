// Package server serves the website and its API.
package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/web"
)

// New returns the HTTP handler for the website and the API.
func New(store *model.Store) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.Projects())
	})

	// Move a requirement to a gate, or out of the pipeline with an empty
	// gateId. In a gate it also needs the runner it is met on.
	mux.HandleFunc("POST /api/projects/{project}/move", func(w http.ResponseWriter, r *http.Request) {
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
		var body model.Change
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Start(r.PathValue("project"), body))
	})

	// Switch a developer's machine to another of their changes.
	mux.HandleFunc("POST /api/projects/{project}/checkouts", func(w http.ResponseWriter, r *http.Request) {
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
		reply(w)(store.Approve(r.PathValue("project"), r.PathValue("item"), body.RequirementID))
	})

	// Create a test, an AI review or an approval, outside the pipeline.
	mux.HandleFunc("POST /api/projects/{project}/requirements", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			Detail   string `json:"detail"`
			Duration string `json:"duration"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Add(r.PathValue("project"), model.Requirement{
			Kind: body.Kind, Name: body.Name, Detail: body.Detail, Duration: body.Duration,
		}))
	})

	mux.HandleFunc("DELETE /api/projects/{project}/requirements/{requirement}", func(w http.ResponseWriter, r *http.Request) {
		reply(w)(store.Delete(r.PathValue("project"), r.PathValue("requirement")))
	})

	// The website is one page. A project has its own address, such as
	// /webshop/requirements, which the page itself reads; so anything that is
	// not a file of the website gets the page.
	files := http.FileServerFS(web.Files)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(web.Files, strings.TrimPrefix(r.URL.Path, "/")); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
	return mux
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the request body is not valid JSON"})
		return false
	}
	return true
}

// reply writes a store result: the updated project, or the error.
func reply(w http.ResponseWriter) func(model.ProjectView, error) {
	return func(v model.ProjectView, err error) {
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, v)
		// The message is shown to the user, without the error's kind on the end.
		case errors.Is(err, model.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrNotFound.Error())})
		case errors.Is(err, model.ErrInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimSuffix(err.Error(), ": "+model.ErrInvalid.Error())})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
