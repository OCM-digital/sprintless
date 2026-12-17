package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
		fmt.Fprint(w, `{"id": 9912, "number": 12, "title": "Track a parcel", "state": "open",
			"assignees": [{"login": "ada"}, {"login": "grace"}], "labels": [{"name": "bug", "color": "d73a4a"}],
			"type": {"name": "Bug"},
			"issue_field_values": [{"issue_field_name": "Priority", "data_type": "single_select", "value": "High", "single_select_option": {"name": "High"}}]}`)
	})
	var under map[string]any
	mux.HandleFunc("POST /repos/acme/webshop/issues/4/sub_issues", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&under)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{}`)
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
	if under != nil {
		t.Errorf("an issue under no epic was put under one: %v", under)
	}
	// Written under an epic, it becomes a sub-issue of the epic's issue.
	if _, err := c.CreateIssue("webshop", model.NewIssue{Title: "Track a parcel", Parent: 4}); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(under); string(got) != `{"sub_issue_id":9912}` {
		t.Errorf("GitHub was told %s about the epic", got)
	}
}

// An organization without issue types or issue fields has no priorities to
// pick, and a requirement is a bug or a feature there, kept as a label: one
// the repository has for it, or one that is made. A Gitea is told which
// labels by their numbers.
func TestIssuesWithoutTypesAndFields(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/webshop/assignees", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "enhancement", "color": "a2eeef"}, {"name": "question", "color": "d876e3"}]`)
	})
	mux.HandleFunc("GET /orgs/acme/issue-fields", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	var made, wrote map[string]any
	mux.HandleFunc("POST /repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&made)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{}`)
	})
	mux.HandleFunc("POST /repos/acme/webshop/issues", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&wrote)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"number": 6, "title": "x", "state": "open", "labels": [{"name": "question"}, {"name": "enhancement"}]}`)
	})
	mux.HandleFunc("PATCH /repos/acme/webshop/issues/6", func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&wrote)
		fmt.Fprint(w, `{"number": 6, "title": "x", "state": "open", "labels": [{"name": "question"}, {"name": "bug"}]}`)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL
	if o, err := c.IssueOptions("webshop"); err != nil || !slices.Equal(o.Types, []string{"Bug", "Feature"}) || len(o.Labels) != 1 || o.Labels[0].Name != "question" || len(o.Priorities) != 0 {
		t.Errorf("options = %+v, %v", o, err)
	}
	// A feature takes the label the repository has for one.
	feature, err := c.CreateIssue("webshop", model.NewIssue{Title: "x", Labels: []string{"question"}, Type: "Feature"})
	if got, _ := json.Marshal(wrote); err != nil || feature.Type != "Feature" || made != nil || string(got) != `{"body":"","labels":["question","enhancement"],"title":"x"}` {
		t.Errorf("a feature = %+v, %v; GitHub was sent %s and made the label %v", feature, err, got, made)
	}
	// Made a bug, it loses that label and gets one that is made for it.
	feature, err = c.UpdateIssue("webshop", 6, model.IssueEdit{NewIssue: model.NewIssue{Title: "x", Labels: []string{"question", "enhancement"}, Type: "Bug"}, Was: feature})
	if got, _ := json.Marshal(wrote["labels"]); err != nil || feature.Type != "Bug" || made["name"] != "bug" || string(got) != `["question","bug"]` || wrote["type"] != nil {
		t.Errorf("a bug = %+v, %v; GitHub was sent %v and made the label %v", feature, err, wrote, made)
	}
	if _, err := c.CreateIssue("webshop", model.NewIssue{Title: "x", Type: "Task"}); err == nil {
		t.Error("a type that is neither a bug nor a feature was taken")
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
	if got, _ := json.Marshal(sent); string(got) != `{"body":"","labels":[4,5],"title":"x"}` {
		t.Errorf("Gitea was sent %s", got)
	}
}

// An issue is changed with one request, and its priority with one more, only
// when it is different. Gitea is told the labels on their own.
func TestUpdateIssue(t *testing.T) {
	var sent, field []byte
	var cleared bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/issue-fields", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id": 7, "name": "Priority", "data_type": "single_select", "options": [{"name": "High"}]}]`)
	})
	mux.HandleFunc("GET /orgs/acme/issue-types", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "Bug", "is_enabled": true}]`)
	})
	mux.HandleFunc("PATCH /repos/acme/webshop/issues/12", func(w http.ResponseWriter, r *http.Request) {
		sent, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `{"number": 12, "title": "Track a parcel", "body": "New text", "state": "closed", "assignees": [{"login": "ada"}], "type": {"name": "Bug"}}`)
	})
	mux.HandleFunc("POST /repos/acme/webshop/issues/12/issue-field-values", func(w http.ResponseWriter, r *http.Request) {
		field, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `[]`)
	})
	mux.HandleFunc("DELETE /repos/acme/webshop/issues/12/issue-field-values/7", func(w http.ResponseWriter, r *http.Request) {
		cleared = true
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	c := &Client{Org: "acme", Token: "token", API: server.URL, HTTP: server.Client()}

	edit := model.IssueEdit{NewIssue: model.NewIssue{Title: "Track a parcel", Body: "New text", Assignees: []string{"ada"}, Type: "Bug", Priority: "High"}, Done: true}
	edit.Was = model.Feature{Type: "Bug"}
	f, err := c.UpdateIssue("webshop", 12, edit)
	if err != nil || f.Ref != "#12" || f.Status != "done" || f.Body != "New text" || f.Priority != "High" || f.Type != "Bug" {
		t.Fatalf("issue = %+v, %v", f, err)
	}
	if want := `{"assignees":["ada"],"body":"New text","labels":[],"state":"closed","title":"Track a parcel"}`; string(sent) != want {
		t.Errorf("GitHub was sent %s", sent)
	}
	if want := `{"issue_field_values":[{"field_id":7,"value":"High"}]}`; string(field) != want {
		t.Errorf("the priority was sent as %s", field)
	}
	// Taking the type and the priority away again.
	edit.Was, edit.Type, edit.Priority = f, "", ""
	if f, err = c.UpdateIssue("webshop", 12, edit); err != nil || !cleared || f.Priority != "" {
		t.Fatalf("issue = %+v, cleared = %v, %v", f, cleared, err)
	}
	if !strings.Contains(string(sent), `"type":null`) {
		t.Errorf("GitHub was sent %s", sent)
	}

	var labels []byte
	gitea := http.NewServeMux()
	gitea.HandleFunc("GET /api/v1/repos/acme/webshop/labels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id": 4, "name": "bug", "color": "d73a4a"}, {"id": 5, "name": "question", "color": "d876e3"}]`)
	})
	gitea.HandleFunc("PATCH /api/v1/repos/acme/webshop/issues/5", func(w http.ResponseWriter, r *http.Request) {
		sent, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `{"number": 5, "title": "x", "state": "open"}`)
	})
	gitea.HandleFunc("PUT /api/v1/repos/acme/webshop/issues/5/labels", func(w http.ResponseWriter, r *http.Request) {
		labels, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `[{"name": "question", "color": "d876e3"}]`)
	})
	stand := httptest.NewServer(gitea)
	defer stand.Close()
	g := NewForGitea(stand.URL, "acme", "token")
	f, err = g.UpdateIssue("webshop", 5, model.IssueEdit{NewIssue: model.NewIssue{Title: "x", Labels: []string{"question"}, Type: "Bug", Priority: "High"}})
	if err != nil || len(f.Labels) != 1 || f.Labels[0].Name != "question" {
		t.Fatalf("issue = %+v, %v", f, err)
	}
	if string(sent) != `{"assignees":[],"body":"","state":"open","title":"x"}` || string(labels) != `{"labels":[4,5]}` {
		t.Errorf("Gitea was sent %s and %s", sent, labels)
	}
}
