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

	rec = do(t, h, "POST", "/api/projects/webshop/move", `{"requirementId":"visual","gateId":"merge","index":0}`)
	var p model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	if p.Gates[1].Requirements[0].ID != "visual" || len(p.Unassigned) != 1 {
		t.Errorf("visual was not moved into merge: %+v", p.Gates[1].Requirements)
	}

	rec = do(t, h, "PATCH", "/api/projects/webshop/requirements/visual", `{"runsOn":"local"}`)
	if rec.Code != 200 {
		t.Errorf("runs on: %d %s", rec.Code, rec.Body)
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
		"unknown gate":    {"POST", "/api/projects/webshop/move", `{"requirementId":"unit","gateId":"nope"}`, 404},
		"bad location":    {"PATCH", "/api/projects/webshop/requirements/unit", `{"runsOn":"moon"}`, 400},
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
