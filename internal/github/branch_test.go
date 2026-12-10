package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// An environment is deployed from a branch: it is made from the main branch,
// and moved forward to the commit a pull request was merged as.
func TestBranchToDeployFrom(t *testing.T) {
	var asked []string
	at := "" // where the branch release is; empty before it is made
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/git/ref/heads/release", func(w http.ResponseWriter, r *http.Request) {
		if at == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"object": {"sha": %q}}`, at)
	})
	mux.HandleFunc("GET /repos/acme/webshop/commits/main", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"sha": "aaa111"}`)
	})
	mux.HandleFunc("POST /repos/acme/webshop/git/refs", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, "make "+body["ref"]+" at "+body["sha"])
		at = body["sha"]
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /repos/acme/webshop/pulls/3", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"head": {"ref": "delivery-time"}}`)
	})
	mux.HandleFunc("PUT /repos/acme/webshop/pulls/3/merge", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"sha": "bbb222", "merged": true}`)
	})
	mux.HandleFunc("DELETE /repos/acme/webshop/git/refs/heads/delivery-time", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /repos/acme/webshop/compare/{range}", func(w http.ResponseWriter, r *http.Request) {
		if at == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ahead := 1
		if r.PathValue("range") == "release..."+at {
			ahead = 0
		}
		fmt.Fprintf(w, `{"ahead_by": %d}`, ahead)
	})
	mux.HandleFunc("PATCH /repos/acme/webshop/git/refs/heads/release", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("move release to %v force=%v", body["sha"], body["force"]))
		at = body["sha"].(string)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL

	if _, err := c.EnsureBranch("webshop", "main"); err == nil {
		t.Error("the main branch was taken as one to deploy from")
	}
	if head, err := c.EnsureBranch("webshop", "release"); err != nil || head != "aaa111" {
		t.Fatalf("made at %q, %v; want the main branch's commit", head, err)
	}
	// One that is there already is taken as it is.
	if head, err := c.EnsureBranch("webshop", "release"); err != nil || head != "aaa111" {
		t.Fatalf("taken at %q, %v", head, err)
	}
	commit, err := c.Merge("acme/webshop", 3)
	if err != nil || commit != "bbb222" {
		t.Fatalf("merged as %q, %v", commit, err)
	}
	if moved, err := c.MoveBranch("webshop", "release", commit); err != nil || !moved {
		t.Errorf("moved = %v, %v", moved, err)
	}
	// A branch that has the commit already stays where it is.
	if moved, err := c.MoveBranch("webshop", "release", commit); err != nil || moved {
		t.Errorf("moved again = %v, %v", moved, err)
	}
	// One that someone removed is made again where it should be.
	at = ""
	if moved, err := c.MoveBranch("webshop", "release", commit); err != nil || !moved {
		t.Errorf("a removed branch: moved = %v, %v", moved, err)
	}
	want := []string{"make refs/heads/release at aaa111", "move release to bbb222 force=false", "make refs/heads/release at bbb222"}
	if !slices.Equal(asked, want) {
		t.Errorf("GitHub was asked %q, want %q", asked, want)
	}
}

// The branches of a repository are read a page at a time.
func TestBranches(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/branches", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `[{"name": "main"}, {"name": "release"}]`)
	})
	mux.HandleFunc("GET /repos/acme/webshop", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"default_branch": "main"}`)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL
	names, main, err := c.Branches("webshop")
	if err != nil || main != "main" || !slices.Equal(names, []string{"main", "release"}) {
		t.Errorf("branches = %v, main %q, %v", names, main, err)
	}
}
