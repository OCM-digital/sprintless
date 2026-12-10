package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
)

// github stands in for GitHub: the code a person comes back with is their login.
type github struct{}

func (github) AuthorizeURL(redirect, state string) string {
	return "https://github.test/authorize?redirect=" + redirect + "&state=" + state
}

func (github) User(code, redirect string) (string, error) {
	if code == "" {
		return "", errors.New("no code")
	}
	return code, nil
}

// signIn walks a person through GitHub and back, and returns the response
// they are met with.
func signIn(t *testing.T, h http.Handler, login string) *httptest.ResponseRecorder {
	t.Helper()
	rec := do(t, h, "GET", "/auth/github/login", "")
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "redirect=https://sprintless.test/auth/github/callback") {
		t.Fatalf("login: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	state := rec.Result().Cookies()[0]
	req := httptest.NewRequest("GET", "/auth/github/callback?code="+login+"&state="+state.Value, nil)
	req.AddCookie(state)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// as sends a request with what says who it comes from: a browser's cookie or
// a machine's token.
func as(h http.Handler, cookie *http.Cookie, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func session(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.MaxAge > 0 {
			return c
		}
	}
	return nil
}

func TestLogin(t *testing.T) {
	store, err := model.OpenStore(filepath.Join(t.TempDir(), "store.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	org := []string{"anna", "jonas"}
	ready := []string{"setup", "up", "package"}
	all := []model.Repository{{Name: "webshop"}, {Name: "payroll"}, {Name: "intranet"}, {Name: "starter", Template: true}}
	store.Apply(org, all, []model.Snapshot{
		{ID: "webshop", Name: "Webshop", Repo: "acme/webshop", Members: []string{"anna", "jonas"}, Commands: ready, Suites: []string{"unit"}},
		{ID: "payroll", Name: "Payroll", Repo: "acme/payroll", Members: []string{"jonas"}, Commands: ready, Suites: []string{"unit"}},
	})
	login := &Login{
		Identity: github{}, Org: "acme", URL: "https://sprintless.test", Secret: []byte("secret"),
		Member: func(name string) (bool, error) { return name == "anna" || name == "jonas", nil },
	}
	h := New(store, login, nil)

	// Nobody is let in before they have signed in, but the page and the
	// question of who you are stay open.
	if rec := do(t, h, "GET", "/api/projects", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("projects without signing in: %d", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/me", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"login":true`) || strings.Contains(rec.Body.String(), `"name"`) {
		t.Errorf("me without signing in: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "GET", "/", ""); rec.Code != 200 {
		t.Errorf("the page without signing in: %d", rec.Code)
	}

	// Only members of the organization get in.
	if rec := signIn(t, h, "stranger"); rec.Code != http.StatusForbidden || session(rec) != nil {
		t.Errorf("a stranger: %d", rec.Code)
	}
	// A sign-in that was not started in this browser is refused.
	if rec := do(t, h, "GET", "/auth/github/callback?code=anna&state=made-up", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("a made-up state: %d", rec.Code)
	}

	// The first to sign in is the administrator; the next is not.
	rec := signIn(t, h, "anna")
	anna := session(rec)
	if rec.Code != http.StatusFound || anna == nil || !anna.HttpOnly || !anna.Secure {
		t.Fatalf("anna signs in: %d, cookie %+v", rec.Code, anna)
	}
	if rec := as(h, anna, "", "GET", "/api/me", ""); !strings.Contains(rec.Body.String(), `"name":"anna"`) || !strings.Contains(rec.Body.String(), `"admin":true`) {
		t.Errorf("anna: %s", rec.Body)
	}
	jonas := session(signIn(t, h, "jonas"))
	if rec := as(h, jonas, "", "GET", "/api/me", ""); !strings.Contains(rec.Body.String(), `"name":"jonas"`) || !strings.Contains(rec.Body.String(), `"admin":false`) {
		t.Errorf("jonas: %s", rec.Body)
	}

	// A project is only there for those with access to its repository.
	if rec := as(h, anna, "", "GET", "/api/projects", ""); !strings.Contains(rec.Body.String(), "acme/webshop") || strings.Contains(rec.Body.String(), "acme/payroll") {
		t.Errorf("anna's projects: %s", rec.Body)
	}
	if rec := as(h, anna, "", "POST", "/api/projects/payroll/requirements", `{"kind":"approval","name":"Mine"}`); rec.Code != http.StatusNotFound {
		t.Errorf("anna changes a project she cannot see: %d", rec.Code)
	}
	// What you may do is for an administrator to say.
	if rec := as(h, jonas, "", "POST", "/api/projects/payroll/requirements", `{"kind":"approval","name":"Mine"}`); rec.Code != http.StatusForbidden {
		t.Errorf("jonas changes the pipeline without the role: %d", rec.Code)
	}
	// Writing a requirement takes no role, only access to the project.
	if rec := as(h, jonas, "", "POST", "/api/projects/payroll/issues", `{"title":"Pay on the last weekday"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Pay on the last weekday") {
		t.Errorf("jonas writes a requirement: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, anna, "", "POST", "/api/projects/payroll/issues", `{"title":"Not hers"}`); rec.Code != http.StatusNotFound {
		t.Errorf("anna writes a requirement in a project she cannot see: %d", rec.Code)
	}
	if rec := as(h, jonas, "", "PUT", "/api/people/jonas/roles", `{"roles":["devops"]}`); rec.Code != http.StatusForbidden {
		t.Errorf("jonas gives himself a role: %d", rec.Code)
	}
	if rec := as(h, anna, "", "PUT", "/api/people/jonas/roles", `{"roles":["devops"]}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"roles":["devops"]`) {
		t.Errorf("anna gives jonas a role: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, jonas, "", "POST", "/api/projects/payroll/requirements", `{"kind":"approval","name":"Mine"}`); rec.Code != 200 {
		t.Errorf("jonas changes his project: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, jonas, "", "GET", "/api/me", ""); !strings.Contains(rec.Body.String(), `"roles":["devops"]`) {
		t.Errorf("jonas: %s", rec.Body)
	}
	if rec := as(h, anna, "", "PUT", "/api/people/jonas/roles", `{"roles":["king"]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a role that does not exist: %d", rec.Code)
	}
	if rec := as(h, anna, "", "PUT", "/api/people/anna/roles", `{"roles":[]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("the only administrator steps down: %d", rec.Code)
	}

	// Only an administrator sees what can become a project, and sets the key.
	if rec := as(h, jonas, "", "GET", "/api/repositories", ""); rec.Code != http.StatusForbidden {
		t.Errorf("jonas lists repositories: %d", rec.Code)
	}
	if rec := as(h, anna, "", "GET", "/api/repositories", ""); !strings.Contains(rec.Body.String(), `"available":[{"name":"intranet"}]`) || !strings.Contains(rec.Body.String(), `"templates":[{"name":"starter","template":true}]`) {
		t.Errorf("repositories: %s", rec.Body)
	}
	if rec := as(h, jonas, "", "PUT", "/api/settings/anthropic-key", `{"key":"sk-ant-secret-1234"}`); rec.Code != http.StatusForbidden {
		t.Errorf("jonas sets the key: %d", rec.Code)
	}
	if rec := as(h, anna, "", "PUT", "/api/settings/anthropic-key", `{"key":"sk-ant-secret-1234"}`); rec.Code != 200 || strings.Contains(rec.Body.String(), "secret") || !strings.Contains(rec.Body.String(), `"ending":"1234"`) {
		t.Errorf("anna sets the key: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, anna, "", "GET", "/api/settings", ""); !strings.Contains(rec.Body.String(), `"set":true`) || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("settings: %s", rec.Body)
	}
	if store.AnthropicKey() != "sk-ant-secret-1234" {
		t.Error("the key was not kept")
	}

	// A machine gets a token from the website, and acts as its owner only.
	rec = as(h, anna, "", "POST", "/api/me/machine-token", "")
	token := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(rec.Body.String()), `{"token":"`), `"}`)
	if rec.Code != 200 || token == "" {
		t.Fatalf("machine token: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, nil, token, "POST", "/api/people/anna/machines", `{"machine":"anna-laptop"}`); rec.Code != 200 {
		t.Errorf("anna's machine: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, nil, token, "POST", "/api/people/jonas/machines", `{"machine":"anna-laptop-2"}`); rec.Code != http.StatusForbidden {
		t.Errorf("anna's machine as jonas: %d", rec.Code)
	}
	if rec := as(h, nil, token, "POST", "/api/me/machine-token", ""); rec.Code != http.StatusForbidden {
		t.Errorf("a machine asks for a token: %d", rec.Code)
	}
	// A change started from her machine is hers, whatever it says.
	if rec := as(h, nil, token, "POST", "/api/projects/webshop/changes", `{"name":"Wishlist","owner":"jonas","machine":"anna-laptop"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"owner":"anna"`) {
		t.Errorf("start a change: %d %s", rec.Code, rec.Body)
	}
	// A machine's token is not a browser's cookie, nor the other way round.
	if rec := as(h, &http.Cookie{Name: sessionCookie, Value: token}, "", "GET", "/api/projects", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("a machine token as a cookie: %d", rec.Code)
	}
	if rec := as(h, nil, anna.Value+"x", "GET", "/api/projects", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("a token that was changed: %d", rec.Code)
	}

	// Signing out forgets the browser.
	if rec := as(h, anna, "", "POST", "/auth/logout", ""); rec.Code != http.StatusNoContent || session(rec) != nil {
		t.Errorf("sign out: %d", rec.Code)
	}
	// Leaving the organization shuts you out, even with a cookie that still holds.
	store.Apply([]string{"anna"}, all, nil)
	if rec := as(h, jonas, "", "GET", "/api/projects", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("jonas after leaving: %d", rec.Code)
	}
}

// An environment is added by those who own the pipeline, and the approval in
// front of it is given by whoever it names, and nobody else.
func TestEnvironmentAndItsApproval(t *testing.T) {
	store, err := model.OpenStore(filepath.Join(t.TempDir(), "store.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	org := []string{"anna", "jonas", "sara"}
	store.Apply(org, []model.Repository{{Name: "webshop"}}, []model.Snapshot{
		{ID: "webshop", Name: "Webshop", Repo: "acme/webshop", Members: org, Commands: []string{"setup", "up", "package"}, Suites: []string{"unit"}},
	})
	login := &Login{
		Identity: github{}, Org: "acme", URL: "https://sprintless.test", Secret: []byte("secret"),
		Member: func(name string) (bool, error) { return slices.Contains(org, name), nil },
	}
	h := New(store, login, nil)
	anna := session(signIn(t, h, "anna")) // the first to sign in is the administrator
	jonas := session(signIn(t, h, "jonas"))
	sara := session(signIn(t, h, "sara"))

	environment := `{"kind":"branch","name":"Production","branch":"release","approvals":[{"name":"Go-live","user":"sara"}]}`
	if rec := as(h, jonas, "", "POST", "/api/projects/webshop/environments", environment); rec.Code != http.StatusForbidden {
		t.Errorf("jonas adds an environment without the role: %d", rec.Code)
	}
	rec := as(h, anna, "", "POST", "/api/projects/webshop/environments", environment)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"to-production"`) {
		t.Fatalf("anna adds an environment: %d %s", rec.Code, rec.Body)
	}
	var added model.ProjectView
	json.Unmarshal(rec.Body.Bytes(), &added)
	approval := added.Steps[len(added.Steps)-3].Requirements[0].ID

	// A change is merged, and then waits for Sara.
	as(h, anna, "", "POST", "/api/people/anna/machines", `{"machine":"laptop"}`)
	rec = as(h, anna, "", "POST", "/api/projects/webshop/changes", `{"name":"Wishlist","machine":"laptop"}`)
	var started model.ProjectView
	json.Unmarshal(rec.Body.Bytes(), &started)
	if rec.Code != 200 || len(started.Items) != 1 {
		t.Fatalf("anna starts a change: %d %s", rec.Code, rec.Body)
	}
	item := "/api/projects/webshop/items/" + started.Items[0].ID
	if rec := as(h, anna, "", "POST", item+"/pull-request", `{}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"gateId":"to-production"`) {
		t.Fatalf("the change after its merge: %d %s", rec.Code, rec.Body)
	}
	body := `{"requirementId":"` + approval + `"}`
	if rec := as(h, jonas, "", "POST", item+"/approvals", body); rec.Code != http.StatusForbidden {
		t.Errorf("jonas gives Sara's approval: %d", rec.Code)
	}
	if rec := as(h, anna, "", "POST", item+"/approvals", body); rec.Code != http.StatusForbidden {
		t.Errorf("an administrator gives Sara's approval: %d", rec.Code)
	}
	if rec := as(h, sara, "", "POST", item+"/approvals", body); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"gateId":""`) {
		t.Errorf("Sara approves: %d %s", rec.Code, rec.Body)
	}

	// Anyone with the role can give an approval that asks for a role.
	if rec := as(h, anna, "", "PUT", "/api/projects/webshop/requirements/"+approval+"/approver", `{"role":"devops"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"role":"devops"`) {
		t.Errorf("anna changes who approves: %d %s", rec.Code, rec.Body)
	}
	if rec := as(h, anna, "", "DELETE", "/api/projects/webshop/environments/production", ""); rec.Code != 200 || strings.Contains(rec.Body.String(), `"id":"to-production"`) {
		t.Errorf("anna takes the environment out: %d %s", rec.Code, rec.Body)
	}
}
