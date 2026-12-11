package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/review"
)

// suggesting is Claude working out how one project is made ready for
// Sprintless, and what came of it. It is kept until someone approves it,
// discards it or asks again; a server that restarts has forgotten it.
type suggesting struct {
	State      string            `json:"state"` // none, working, ready or failed
	Step       string            `json:"step,omitempty"`
	Error      string            `json:"error,omitempty"`
	By         string            `json:"by,omitempty"` // who asked
	Suggestion *model.Suggestion `json:"suggestion,omitempty"`

	cancel context.CancelFunc
}

// compatibility holds what is being suggested, per project.
type compatibility struct {
	mu   sync.Mutex
	jobs map[string]*suggesting
}

func (c *compatibility) get(project string) suggesting {
	c.mu.Lock()
	defer c.mu.Unlock()
	if job := c.jobs[project]; job != nil {
		return *job
	}
	return suggesting{State: "none"}
}

// drop forgets what is suggested for a project, and stops Claude if it is
// still at it.
func (c *compatibility) drop(project string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if job := c.jobs[project]; job != nil {
		job.cancel()
		delete(c.jobs, project)
	}
}

// start has Claude suggest how a project is made ready, unless it is at it
// already, and returns at once.
func (c *compatibility) start(store *model.Store, project, key, note, by string) suggesting {
	c.mu.Lock()
	defer c.mu.Unlock()
	if job := c.jobs[project]; job != nil {
		if job.State == "working" {
			return *job
		}
		job.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &suggesting{State: "working", Step: "Reading the repository", By: by, cancel: cancel}
	if c.jobs == nil {
		c.jobs = map[string]*suggesting{}
	}
	c.jobs[project] = job
	// set changes the job, as long as it is still the one for the project.
	set := func(change func(*suggesting)) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.jobs[project] == job {
			change(job)
		}
	}
	go func() {
		defer cancel()
		var suggestion model.Suggestion
		repo, err := store.CompatibilitySource(project)
		if err == nil {
			suggestion, err = review.SuggestCompatibility(ctx, key, repo, note, func(step string) {
				set(func(j *suggesting) { j.Step = step })
			}, claudeOptions...)
		}
		set(func(j *suggesting) {
			j.Step = ""
			if err != nil {
				j.State, j.Error = "failed", errorText(err)
				return
			}
			j.State, j.Suggestion = "ready", &suggestion
		})
	}()
	return *job
}

// compatibilityRoutes are how a project that is not ready for Sprintless is
// made so: Claude suggests the files to add or change, and someone who may
// work on the project reads the suggestion and approves it.
func compatibilityRoutes(mux *http.ServeMux, store *model.Store, may func(http.ResponseWriter, *http.Request, ...string) bool) {
	jobs := &compatibility{}

	mux.HandleFunc("GET /api/projects/{project}/compatibility", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, jobs.get(r.PathValue("project")))
	})

	// Ask Claude. The answer takes a minute or more, so it is fetched with
	// the GET above while it is worked on.
	mux.HandleFunc("POST /api/projects/{project}/compatibility", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Note string `json:"note"`
		}
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) || !readJSON(w, r, &body) {
			return
		}
		key := store.AnthropicKey()
		if key == "" {
			writeError(w, fmt.Errorf("No Anthropic key is set. An administrator sets one under Administration: %w", model.ErrInvalid))
			return
		}
		project := r.PathValue("project")
		// Said now, and not a minute from now, when it is nothing Claude can do.
		if _, err := store.CompatibilitySource(project); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, jobs.start(store, project, key, body.Note, user(r)))
	})

	// Approve what is suggested: it is committed to the main branch. The
	// commit it was made from is named, so what is approved is what was read.
	mux.HandleFunc("POST /api/projects/{project}/compatibility/approve", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Commit string `json:"commit"`
		}
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) || !readJSON(w, r, &body) {
			return
		}
		project := r.PathValue("project")
		job := jobs.get(project)
		if job.State != "ready" || job.Suggestion.Commit != body.Commit {
			writeError(w, fmt.Errorf("That suggestion is no longer the one that is here. Look at it again: %w", model.ErrInvalid))
			return
		}
		v, err := store.ApproveCompatibility(project, *job.Suggestion, user(r))
		if err == nil {
			jobs.drop(project)
		}
		reply(w)(v, err)
	})

	mux.HandleFunc("DELETE /api/projects/{project}/compatibility", func(w http.ResponseWriter, r *http.Request) {
		if !may(w, r, model.RoleDeveloper, model.RoleDevOps) {
			return
		}
		jobs.drop(r.PathValue("project"))
		writeJSON(w, http.StatusOK, suggesting{State: "none"})
	})
}

// errorText is an error as it is shown to people, without its kind on the end.
func errorText(err error) string {
	text := err.Error()
	for _, kind := range []error{model.ErrInvalid, model.ErrNotFound, model.ErrForbidden} {
		text = strings.TrimSuffix(text, ": "+kind.Error())
	}
	return text
}
