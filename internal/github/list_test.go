package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Every repository is listed, however many pages they are on, and one is
// only gone when GitHub says so for its name.
func TestListAndGone(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/members", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"login": "anna"}]`)
	})
	mux.HandleFunc("GET /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		n := map[string]int{"": 100, "1": 100, "2": 30}[r.URL.Query().Get("page")]
		repos := make([]map[string]string, n)
		for i := range repos {
			repos[i] = map[string]string{"name": fmt.Sprintf("repo-%s-%d", r.URL.Query().Get("page"), i)}
		}
		json.NewEncoder(w).Encode(repos)
	})
	mux.HandleFunc("GET /repos/acme/there", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"name": "there"}`) })
	mux.HandleFunc("GET /repos/acme/shaky", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "{}", http.StatusBadGateway) })
	server := httptest.NewServer(mux)
	defer server.Close()
	c := New("acme", "token")
	c.API = server.URL

	if _, repos, err := c.List(); err != nil || len(repos) != 130 {
		t.Errorf("%d repositories were listed, not 130: %v", len(repos), err)
	}
	if gone, err := c.Gone("there"); gone || err != nil {
		t.Errorf("a repository that is there: %v %v", gone, err)
	}
	if gone, err := c.Gone("deleted"); !gone || err != nil {
		t.Errorf("a repository that is not there: %v %v", gone, err)
	}
	// GitHub not answering says nothing about the repository.
	if gone, err := c.Gone("shaky"); gone || err == nil {
		t.Errorf("when GitHub does not answer: %v %v", gone, err)
	}
}

// A repository is archived and deleted, and GitHub saying no is explained.
func TestArchiveAndDelete(t *testing.T) {
	var asked []string
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /repos/acme/old", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("archive %v", body["archived"]))
		fmt.Fprint(w, `{"name": "old", "archived": true}`)
	})
	mux.HandleFunc("DELETE /repos/acme/old", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, "delete")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /repos/acme/kept", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message": "Must have admin rights to Repository."}`, http.StatusForbidden)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	c := New("acme", "token")
	c.API = server.URL

	if err := c.Archive("old"); err != nil {
		t.Error(err)
	}
	if err := c.DeleteRepository("old"); err != nil {
		t.Error(err)
	}
	if want := []string{"archive true", "delete"}; !slices.Equal(asked, want) {
		t.Errorf("GitHub was asked %v, not %v", asked, want)
	}
	// One that is not there is deleted already.
	if err := c.DeleteRepository("never"); err != nil {
		t.Errorf("deleting a repository that is not there: %v", err)
	}
	if err := c.DeleteRepository("kept"); err == nil || !strings.Contains(err.Error(), "Administration") {
		t.Errorf("GitHub refusing to delete: %v", err)
	}
}
