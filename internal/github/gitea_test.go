package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// A Gitea stands in for GitHub when Sprintless is developed. It is asked the
// same way, but for the few things it does differently.
func TestGiteaStandsInForGitHub(t *testing.T) {
	var asked []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/orgs/acme/members", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"login": "ada"}]`)
	})
	mux.HandleFunc("GET /api/v1/orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "webshop", "full_name": "acme/webshop"}, {"name": "start", "full_name": "acme/start", "template": true}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/webshop/assignees", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"login": "ada"}, {"login": "grace"}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/webshop/contents/Makefile", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/webshop/issues", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"number": 2, "title": "Second", "state": "open"}, {"number": 1, "title": "First", "state": "open"}]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/webshop/pulls", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/webshop/pulls/3", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"head": {"ref": "delivery-time"}}`)
	})
	mux.HandleFunc("POST /api/v1/repos/acme/webshop/pulls/3/merge", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, "merge "+body["Do"])
	})
	mux.HandleFunc("DELETE /api/v1/repos/acme/webshop/branches/{branch}", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, "remove "+r.PathValue("branch"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/repos/acme/start/generate", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("generate %v with content %v", body["name"], body["git_content"]))
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("GET /api/v1/repos/acme/new-site/contents/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("POST /api/v1/orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("make %v template=%v", body["name"], body["template"]))
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("POST /api/v1/repos/acme/sprintless-start/contents", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Files []map[string]string `json:"files"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("%d files in one commit", len(body.Files)))
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("PUT /api/v1/repos/acme/sprintless-start/topics", func(w http.ResponseWriter, r *http.Request) {
		var body map[string][]string
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("topics %v", body["topics"]))
		w.WriteHeader(http.StatusNoContent)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := NewForGitea(forge.URL+"/", "acme", "token")

	_, repos, err := c.List()
	if err != nil || len(repos) != 2 || repos[0].Template || !repos[1].Template {
		t.Fatalf("repositories = %+v, %v; want webshop and the template start", repos, err)
	}
	snap, err := c.Snapshot("webshop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(snap.Members, []string{"ada", "grace"}) {
		t.Errorf("members = %v, want everyone who can work on it", snap.Members)
	}
	if f := snap.Epics[0].Features; len(f) != 2 || f[0].Ref != "#1" {
		t.Errorf("tasks = %+v, want the oldest first", f)
	}
	if _, err := c.Merge("acme/webshop", 3); err != nil {
		t.Fatal(err)
	}
	if err := c.Create("new-site", "start"); err != nil {
		t.Fatal(err)
	}
	// The organization's template is not marked as made for Sprintless, so
	// the one that comes with Sprintless is put beside it.
	if made, err := c.StartTemplate("sprintless-start", "Start here", starter); err != nil || !made {
		t.Fatalf("made = %v, %v; want the template put there", made, err)
	}
	want := []string{
		"merge squash", "remove delivery-time", "generate new-site with content true",
		"make sprintless-start template=true", "3 files in one commit", "topics [sprintless-template]",
	}
	if !slices.Equal(asked, want) {
		t.Errorf("Gitea was asked %q, want %q", asked, want)
	}

	// People sign in through an OAuth2 application there, which wants to be
	// told what GitHub takes for granted.
	signIn := GiteaSignIn(forge.URL, "id", "secret")
	if got, want := signIn.AuthorizeURL("http://here/back", "s"), forge.URL+"/login/oauth/authorize?client_id=id&redirect_uri=http%3A%2F%2Fhere%2Fback&response_type=code&state=s"; got != want {
		t.Errorf("sign in at %s, want %s", got, want)
	}
}
