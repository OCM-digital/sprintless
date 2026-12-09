package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestAPI(t *testing.T) {
	h := New(model.NewDemoStore(), nil)

	rec := do(t, h, "GET", "/api/projects", "")
	var projects []model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &projects); err != nil || rec.Code != 200 {
		t.Fatalf("GET projects: %d %v", rec.Code, err)
	}
	if len(projects) != 2 || len(projects[0].Items) != 6 {
		t.Fatalf("unexpected demo data: %d projects", len(projects))
	}

	rec = do(t, h, "POST", "/api/projects/webshop/move", `{"requirementId":"visual","gateId":"merge","runsOn":"github"}`)
	var p model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	merge := p.Steps[5]
	if last := merge.Requirements[len(merge.Requirements)-1]; merge.ID != "merge" || last.ID != "visual" || last.RunsOn != "github" || len(p.Unassigned) != 3 {
		t.Errorf("visual was not moved into merge: %+v", merge)
	}

	rec = do(t, h, "POST", "/api/projects/webshop/actions/deploy-test", `{"runsOn":"github"}`)
	if rec.Code != 200 {
		t.Errorf("place action: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/items/v2.7.3/approvals", `{"requirementId":"release-approval"}`)
	if rec.Code != 200 {
		t.Errorf("approve: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/changes", `{"name":"Gift card balance","owner":"Anna","machine":"anna-thinkpad","features":["f-202"]}`)
	if rec.Code != 200 {
		t.Errorf("start change: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/checkouts", `{"machine":"anna-thinkpad","itemId":"wishlist"}`)
	if rec.Code != 200 {
		t.Errorf("checkout: %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, h, "GET", "/api/people", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "anna-thinkpad") {
		t.Errorf("people: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/requirements", `{"kind":"suite","name":"checkout","duration":"5 min"}`)
	if rec.Code != 200 {
		t.Errorf("add: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "DELETE", "/api/projects/webshop/requirements/checkout", "")
	if rec.Code != 200 {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}

	if rec = do(t, h, "GET", "/api/projects/webshop/issue-options", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"priorities":["Urgent"`) {
		t.Errorf("issue options: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/issues", `{"title":"Track a parcel","assignees":["Anna"],"labels":["bug"],"type":"Feature","priority":"High"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"title":"Track a parcel","ref":"#216"`) || !strings.Contains(rec.Body.String(), `"priority":"High"`) {
		t.Errorf("write a requirement: %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, h, "POST", "/api/projects/webshop/issues", `{"title":" "}`); rec.Code != 400 {
		t.Errorf("a requirement without a title: %d", rec.Code)
	}

	rec = do(t, h, "POST", "/api/projects/webshop/items/suggestions/results", `{"requirementId":"unit","status":"passed","summary":"Passed in 2 s"}`)
	if rec.Code != 200 {
		t.Errorf("report: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/items/suggestions/sync", `{"unsynced":"1 file changed"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "1 file changed") {
		t.Errorf("sync: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/items/wishlist/pull-request", `{"draft":true}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"draft":true`) {
		t.Errorf("open pull request: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/items/wishlist/ready", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"draft":true`) {
		t.Errorf("ready: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/people/Anna/machines", `{"machine":"anna-new"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "anna-new") {
		t.Errorf("add machine: %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, h, "GET", "/api/info", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"demo":true`) {
		t.Errorf("info: %d %s", rec.Code, rec.Body)
	}
	// The install script knows the address it was fetched from.
	if rec = do(t, h, "GET", "/install.sh", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `server="http://example.com"`) || strings.Contains(rec.Body.String(), "{{") {
		t.Errorf("install.sh: %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, h, "GET", "/download/sprintless", ""); rec.Code != 200 || rec.Body.Len() < 1000 {
		t.Errorf("download: %d, %d bytes", rec.Code, rec.Body.Len())
	}

	for name, c := range map[string]struct {
		method, path, body string
		want               int
	}{
		"unknown project":  {"POST", "/api/projects/nope/move", `{"requirementId":"unit","gateId":"merge"}`, 404},
		"unknown gate":     {"POST", "/api/projects/webshop/move", `{"requirementId":"unit","gateId":"nope","runsOn":"github"}`, 404},
		"no developer":     {"POST", "/api/projects/webshop/move", `{"requirementId":"unit","gateId":"merge","runsOn":"developer"}`, 400},
		"laptop deploy":    {"POST", "/api/projects/webshop/actions/deploy-test", `{"runsOn":"developer"}`, 400},
		"bad test name":    {"POST", "/api/projects/webshop/requirements", `{"kind":"suite","name":"Check Out"}`, 400},
		"deleted twice":    {"DELETE", "/api/projects/webshop/requirements/checkout", "", 404},
		"review on github": {"POST", "/api/projects/webshop/move", `{"requirementId":"pr-review","gateId":"merge","runsOn":"github"}`, 400},
		"nameless change":  {"POST", "/api/projects/webshop/changes", `{"name":" ","owner":"Anna","machine":"anna-thinkpad"}`, 400},
		"not ready yet":    {"POST", "/api/projects/webshop/items/suggestions/pull-request", `{}`, 400},
		"not a draft":      {"POST", "/api/projects/webshop/items/pr-215/ready", "", 400},
		"unknown person":   {"POST", "/api/people/Nobody/machines", `{"machine":"x"}`, 404},
		"bad json":         {"POST", "/api/projects/webshop/move", `{`, 400},
	} {
		if rec := do(t, h, c.method, c.path, c.body); rec.Code != c.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, c.want)
		}
	}

	// A project's address gets the page too; the page works out the rest.
	for _, path := range []string{"/webshop", "/webshop/requirements"} {
		if rec := do(t, h, "GET", path, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "<title>Sprintless</title>") {
			t.Errorf("%s: status %d", path, rec.Code)
		}
	}
	if rec := do(t, h, "GET", "/style.css", ""); rec.Code != 200 || strings.Contains(rec.Body.String(), "<title>") {
		t.Errorf("style.css: status %d, or the page was served in its place", rec.Code)
	}
	if rec := do(t, h, "GET", "/mark.png", ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("mark.png: status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := do(t, h, "GET", "/api/nope", ""); rec.Code != 404 {
		t.Errorf("unknown API address: status %d, want 404", rec.Code)
	}
	if len(projects[0].Members) == 0 {
		t.Error("the demo project has no members")
	}
	// The page asks for its script by what is in it, so an old copy kept by a proxy is never used.
	if rec := do(t, h, "GET", "/", ""); !strings.Contains(rec.Body.String(), `src="/app.js?v=`) || !strings.Contains(rec.Body.String(), `href="/style.css?v=`) || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the page does not name its build: %s", rec.Header())
	}
	if rec := do(t, h, "GET", "/app.js?v=abc", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "function render()") {
		t.Errorf("app.js: status %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Sprintless") {
		t.Errorf("website: status %d", rec.Code)
	}
}
