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
	h := New(model.NewDemoStore())

	rec := do(t, h, "GET", "/api/projects", "")
	var projects []model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &projects); err != nil || rec.Code != 200 {
		t.Fatalf("GET projects: %d %v", rec.Code, err)
	}
	if len(projects) != 2 || len(projects[0].Items) != 5 {
		t.Fatalf("unexpected demo data: %d projects", len(projects))
	}

	rec = do(t, h, "POST", "/api/projects/webshop/move", `{"requirementId":"visual","gateId":"merge","runsOn":"github"}`)
	var p model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	merge := p.Steps[5]
	if last := merge.Requirements[len(merge.Requirements)-1]; merge.ID != "merge" || last.ID != "visual" || last.RunsOn != "github" || len(p.Unassigned) != 1 {
		t.Errorf("visual was not moved into merge: %+v", merge)
	}

	rec = do(t, h, "POST", "/api/projects/webshop/actions/deploy-test", `{"runsOn":"github"}`)
	if rec.Code != 200 {
		t.Errorf("place action: %d %s", rec.Code, rec.Body)
	}
	rec = do(t, h, "POST", "/api/projects/webshop/requirements", `{"gateId":"merge","kind":"approval"}`)
	if rec.Code != 200 {
		t.Errorf("add: %d %s", rec.Code, rec.Body)
	}

	for name, c := range map[string]struct {
		method, path, body string
		want               int
	}{
		"unknown project": {"POST", "/api/projects/nope/move", `{"requirementId":"unit","gateId":"merge"}`, 404},
		"unknown gate":    {"POST", "/api/projects/webshop/move", `{"requirementId":"unit","gateId":"nope","runsOn":"github"}`, 404},
		"no developer":    {"POST", "/api/projects/webshop/move", `{"requirementId":"unit","gateId":"merge","runsOn":"developer"}`, 400},
		"laptop deploy":   {"POST", "/api/projects/webshop/actions/deploy-test", `{"runsOn":"developer"}`, 400},
		"bad json":        {"POST", "/api/projects/webshop/move", `{`, 400},
	} {
		if rec := do(t, h, c.method, c.path, c.body); rec.Code != c.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, c.want)
		}
	}

	if rec := do(t, h, "GET", "/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Sprintless") {
		t.Errorf("website: status %d", rec.Code)
	}
}
