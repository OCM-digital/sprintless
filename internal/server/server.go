// Package server serves the website and its API.
package server

import (
	"encoding/json"
	"errors"
	"net/http"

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
	// gateId. A test suite also says which runner it will run on.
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

	// Add an approval or an AI review to a gate.
	mux.HandleFunc("POST /api/projects/{project}/requirements", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			GateID string `json:"gateId"`
			Kind   string `json:"kind"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		reply(w)(store.Add(r.PathValue("project"), body.GateID, body.Kind))
	})

	mux.Handle("GET /", http.FileServerFS(web.Files))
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
		case errors.Is(err, model.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.Is(err, model.ErrInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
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
