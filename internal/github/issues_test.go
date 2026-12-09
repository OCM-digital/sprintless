package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

// An issue is made with what GitHub lets it carry: assignees, labels, one of
// the organization's types and a value for its field Priority.
func TestCreateIssue(t *testing.T) {
	var sent map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/assignees", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"login": "ada"}, {"login": "grace"}]`)
	})
	mux.HandleFunc("GET /repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "bug", "color": "d73a4a"}]`)
	})
	mux.HandleFunc("GET /orgs/acme/issue-types", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "Task", "is_enabled": true}, {"name": "Bug", "is_enabled": true}, {"name": "Old", "is_enabled": false}]`)
	})
	mux.HandleFunc("GET /orgs/acme/issue-fields", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id": 3, "name": "Effort", "data_type": "number"},
			{"id": 7, "name": "Priority", "data_type": "single_select", "options": [
				{"name": "Low", "priority": 3}, {"name": "Urgent", "priority": 1}, {"name": "High", "priority": 2}]}]`)
	})
	mux.HandleFunc("POST /repos/acme/webshop/issues", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"number": 12, "title": "Track a parcel", "state": "open",
			"assignees": [{"login": "ada"}, {"login": "grace"}], "labels": [{"name": "bug", "color": "d73a4a"}],
			"type": {"name": "Bug"},
			"issue_field_values": [{"issue_field_name": "Priority", "data_type": "single_select", "value": "High", "single_select_option": {"name": "High"}}]}`)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL

	o, err := c.IssueOptions("webshop")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Assignees, []string{"ada", "grace"}) || len(o.Labels) != 1 || !slices.Equal(o.Types, []string{"Task", "Bug"}) || !slices.Equal(o.Priorities, []string{"Urgent", "High", "Low"}) {
		t.Errorf("options = %+v", o)
	}
	f, err := c.CreateIssue("webshop", model.NewIssue{Title: "Track a parcel", Body: "So people know.", Assignees: []string{"ada", "grace"}, Labels: []string{"bug"}, Type: "Bug", Priority: "High", By: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	if f.Ref != "#12" || f.Assignee != "ada" || len(f.Assignees) != 2 || f.Labels[0].Name != "bug" || f.Type != "Bug" || f.Priority != "High" {
		t.Errorf("issue = %+v", f)
	}
	want := `{"assignees":["ada","grace"],"body":"So people know.\n\n_Written in Sprintless by @ada._","issue_field_values":[{"field_id":7,"value":"High"}],"labels":["bug"],"title":"Track a parcel","type":"Bug"}`
	if got, _ := json.Marshal(sent); string(got) != want {
		t.Errorf("GitHub was sent %s, want %s", got, want)
	}
}

// An organization without issue types or issue fields has none to pick, and a
// Gitea is told which labels by their numbers.
func TestIssuesWithoutTypesAndFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/assignees", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /orgs/acme/issue-fields", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL
	if o, err := c.IssueOptions("webshop"); err != nil || len(o.Types) != 0 || len(o.Priorities) != 0 {
		t.Errorf("options = %+v, %v", o, err)
	}
	if _, err := c.CreateIssue("webshop", model.NewIssue{Title: "x", Priority: "High"}); err == nil {
		t.Error("a priority was taken where there is no such field")
	}

	var sent map[string]any
	gitea := http.NewServeMux()
	gitea.HandleFunc("GET /api/v1/repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id": 4, "name": "bug", "color": "d73a4a"}, {"id": 5, "name": "question", "color": "d876e3"}]`)
	})
	gitea.HandleFunc("POST /api/v1/repos/acme/webshop/issues", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"number": 5, "title": "x", "state": "open", "labels": [{"name": "question", "color": "d876e3"}]}`)
	})
	stand := httptest.NewServer(gitea)
	defer stand.Close()
	g := NewForGitea(stand.URL, "acme", "token")
	f, err := g.CreateIssue("webshop", model.NewIssue{Title: "x", Labels: []string{"question"}, Type: "Bug", Priority: "High"})
	if err != nil || f.Ref != "#5" || f.Labels[0].Name != "question" {
		t.Fatalf("issue = %+v, %v", f, err)
	}
	if got, _ := json.Marshal(sent); string(got) != `{"body":"","labels":[5],"title":"x"}` {
		t.Errorf("Gitea was sent %s", got)
	}
}
