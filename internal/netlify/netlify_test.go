package netlify

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/templates"
)

// A Netlify with one site in it, which also is that site as visitors see it.
func fake(t *testing.T) (*Client, *[]string, *string) {
	t.Helper()
	calls, blob := &[]string{}, new(string)
	mux := http.NewServeMux()
	var address string
	host := func() map[string]any {
		return map[string]any{
			"id": "main", "name": "acme", "ssl_url": address + "/seen", "account_id": "acc", "account_slug": "acme",
			"build_settings": map[string]any{"provider": "github", "repo_path": "org/website", "installation_id": 7},
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*calls = append(*calls, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/sites":
			if r.URL.Query().Get("name") != "" {
				json.NewEncoder(w).Encode([]any{})
				return
			}
			json.NewEncoder(w).Encode([]any{host()})
		case "GET /api/sites/main":
			json.NewEncoder(w).Encode(host())
		case "POST /api/acme/sites":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"id": "sub", "name": "acme-podcast", "ssl_url": "https://acme-podcast.netlify.app", "account_id": "acc"})
		case "DELETE /api/accounts/acc/env/BASE_PATH":
			w.WriteHeader(http.StatusNotFound)
		case "POST /api/accounts/acc/env", "POST /api/sites/sub/builds":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`[]`))
		case "PUT /api/blobs/main/site:sprintless/subsites":
			if r.Header.Get("Accept") != "application/json;type=signed-url" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"url": address + "/signed"})
		case "PUT /signed":
			*blob = string(body)
		case "GET /api/dns_zones":
			json.NewEncoder(w).Encode([]any{map[string]any{"id": "zone", "name": "example.com", "account_slug": "acme"}})
		case "GET /api/dns_zones/zone":
			json.NewEncoder(w).Encode(map[string]any{"id": "zone", "name": "example.com", "supported_record_types": []string{"A", "CNAME", "NETLIFY"}})
		case "GET /api/dns_zones/zone/dns_records":
			json.NewEncoder(w).Encode([]any{map[string]any{"hostname": "www.example.com", "type": "NETLIFY"}})
		case "POST /api/dns_zones/zone/dns_records", "POST /api/sites/sub/ssl":
			w.WriteHeader(http.StatusCreated)
		case "GET /seen/.sprintless/subsites":
			w.Write([]byte(`{"sprintless":"subsites","version":1}`))
		case "GET /api/sites/sub/deploys":
			json.NewEncoder(w).Encode([]any{
				map[string]any{"id": "d2", "state": "building", "commit_ref": "bbb", "admin_url": "https://app.netlify.example/sites/sub"},
				map[string]any{"id": "d1", "state": "error", "commit_ref": "aaa", "error_message": "Build script returned non-zero exit code: 2"},
				map[string]any{"id": "d0", "state": "ready", "commit_ref": nil},
			})
		case "PUT /api/sites/sub/disable", "PUT /api/sites/sub/enable":
			w.WriteHeader(http.StatusNoContent)
		case "PATCH /api/sites/sub":
			var asked map[string]any
			json.Unmarshal(body, &asked)
			build, _ := asked["build_settings"].(map[string]any)
			json.NewEncoder(w).Encode(map[string]any{"id": "sub", "sso_login": asked["sso_login"], "build_settings": build})
		case "PATCH /api/sites/main":
			// A plan without private sites: the setting is not taken.
			json.NewEncoder(w).Encode(map[string]any{"id": "main"})
		case "GET /seen/about":
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	address = srv.URL
	return &Client{API: srv.URL + "/api"}, calls, blob
}

func TestClient(t *testing.T) {
	c, calls, blob := fake(t)

	if _, err := c.Sites("bad"); err == nil {
		t.Error("a token Netlify does not accept went unnoticed")
	}
	sites, err := c.Sites("good")
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites: %v %+v", err, sites)
	}
	host := sites[0]
	if !host.Ready || host.Name != "acme" || host.Installation != 7 || host.Repo != "org/website" || host.AccountSlug != "acme" {
		t.Errorf("the site: %+v", host)
	}
	if one, err := c.Site("good", "main"); err != nil || !reflect.DeepEqual(one, host) {
		t.Errorf("the site asked for alone: %v %+v", err, one)
	}

	if there, err := c.Answers(host.URL + "/about"); err != nil || !there {
		t.Errorf("a page that is there: %v %v", there, err)
	}
	if there, err := c.Answers(host.URL + "/podcast"); err != nil || there {
		t.Errorf("a page that is not there: %v %v", there, err)
	}

	*calls = nil
	sub, err := c.CreateSubsite("good", host, "acme-podcast", "org/podcast", "release", "/podcast")
	if err != nil {
		t.Fatal(err)
	}
	if sub.ID != "sub" || sub.URL != "https://acme-podcast.netlify.app" {
		t.Errorf("the subsite: %+v", sub)
	}
	want := []string{
		`GET /api/sites?filter=all&name=acme-podcast`,
		`POST /api/acme/sites {"name":"acme-podcast","repo":{"allowed_branches":["release"],"installation_id":7,"provider":"github","repo_branch":"release","repo_path":"org/podcast"}}`,
		`DELETE /api/accounts/acc/env/BASE_PATH?site_id=sub`,
		`POST /api/accounts/acc/env?site_id=sub [{"key":"BASE_PATH","values":[{"context":"all","value":"/podcast"}]}]`,
		`POST /api/sites/sub/builds {}`,
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("what Netlify was asked:\n%s", strings.Join(*calls, "\n"))
	}

	if err := c.SetRoutes("good", "main", map[string]string{"/podcast": sub.URL}); err != nil {
		t.Fatal(err)
	}
	if *blob != `{"/podcast":"https://acme-podcast.netlify.app"}` {
		t.Errorf("the paths Netlify was given: %s", *blob)
	}
	if err := c.SetRoutes("good", "main", nil); err != nil || *blob != `{}` {
		t.Errorf("no paths: %v %s", err, *blob)
	}
	var _ model.Hosting = c

	// A site of its own, at an address under a domain whose DNS is on Netlify.
	domains, err := c.Domains("good")
	if err != nil || len(domains) != 1 || domains[0].Name != "example.com" || !reflect.DeepEqual(domains[0].Taken, []string{"www.example.com"}) {
		t.Fatalf("domains: %+v %v", domains, err)
	}
	*calls = nil
	made, err := c.CreateSite("good", domains[0], "new-example-com", "new.example.com", "org/shop", "release")
	if err != nil {
		t.Fatal(err)
	}
	if made.ID != "sub" || made.URL != "https://new.example.com" {
		t.Errorf("the site: %+v", made)
	}
	want = []string{
		`GET /api/sites?filter=all&per_page=100&page=1`,
		`POST /api/acme/sites?configure_dns=true {"custom_domain":"new.example.com","name":"new-example-com","repo":{"allowed_branches":["release"],"installation_id":7,"provider":"github","repo_branch":"release","repo_path":"org/shop"}}`,
		`GET /api/dns_zones/zone/dns_records`,
		`GET /api/dns_zones/zone`,
		`POST /api/dns_zones/zone/dns_records {"hostname":"new.example.com","type":"NETLIFY","value":"acme-podcast.netlify.app"}`,
		`POST /api/sites/sub/ssl`,
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("what Netlify was asked:\n%s", strings.Join(*calls, "\n"))
	}
	// From an organization Netlify builds nothing from yet, there is no way in.
	if _, err := c.CreateSite("good", domains[0], "x-example-com", "x.example.com", "other/shop", "release"); err == nil {
		t.Error("a site was made without a connection to GitHub to build it through")
	}
}

// The edge function Sprintless puts in a repository itself needs nothing
// installed, and is the one the templates for websites have.
func TestStandaloneEdgeFunction(t *testing.T) {
	alone := string(StandaloneEdgeFunction())
	if strings.Contains(alone, "npm install") || strings.Contains(alone, `from "@netlify/blobs"`) || !strings.Contains(alone, `from "https://esm.sh/@netlify/blobs"`) || !strings.Contains(alone, "Sprintless put this file here") {
		t.Errorf("the edge function for a repository:\n%s", alone)
	}
	for _, tmpl := range templates.All {
		in, err := fs.ReadFile(tmpl.Files(), EdgeFunctionPath)
		if errors.Is(err, fs.ErrNotExist) {
			// A template that is not a website for Netlify, such as the one
			// with a database, has no edge function at all.
			continue
		}
		if err != nil || string(in) != alone {
			t.Errorf("the template %s has another edge function than the one Sprintless adds: %v", tmpl.Name, err)
		}
	}
}

// Netlify is asked how far it has got with the deploy of a commit.
func TestDeploy(t *testing.T) {
	c, _, _ := fake(t)
	if d, err := c.Deploy("good", "sub", "bbb"); err != nil || !d.Found || d.State != "building" || d.URL != "https://app.netlify.example/sites/sub/deploys/d2" {
		t.Errorf("one being built: %+v, %v", d, err)
	}
	if d, err := c.Deploy("good", "sub", "aaa"); err != nil || d.State != "error" || !strings.Contains(d.Problem, "exit code") {
		t.Errorf("one that failed: %+v, %v", d, err)
	}
	if d, err := c.Deploy("good", "sub", "ccc"); err != nil || d.Found {
		t.Errorf("one Netlify has not heard of: %+v, %v", d, err)
	}
}

// A site is made private, taken offline and put back for everyone to see.
func TestSetAccess(t *testing.T) {
	c, calls, _ := fake(t)
	if err := c.SetAccess("good", "sub", model.AccessPublic, model.AccessPrivate); err != nil {
		t.Fatal(err)
	}
	if err := c.SetAccess("good", "sub", model.AccessPrivate, model.AccessOffline); err != nil {
		t.Fatal(err)
	}
	if err := c.SetAccess("good", "sub", model.AccessOffline, model.AccessPublic); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`PATCH /api/sites/sub {"sso_login":true,"sso_login_context":"all"}`,
		"PUT /api/sites/sub/disable?reason=Taken+offline+in+Sprintless",
		"PUT /api/sites/sub/enable",
		`PATCH /api/sites/sub {"sso_login":false,"sso_login_context":"all"}`,
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("Netlify was asked:\n%s", strings.Join(*calls, "\n"))
	}
	// Nothing is called private that Netlify did not make so.
	if err := c.SetAccess("good", "main", model.AccessPublic, model.AccessPrivate); err == nil {
		t.Error("a site Netlify left open was taken as private")
	}
}

// A site is set to be deployed from another branch, and Netlify's answer is read.
func TestSetBranch(t *testing.T) {
	c, calls, _ := fake(t)
	if err := c.SetBranch("good", "sub", "release"); err != nil {
		t.Fatal(err)
	}
	if want := []string{`PATCH /api/sites/sub {"build_settings":{"repo_branch":"release"}}`}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("Netlify was asked: %v", *calls)
	}
	if err := c.SetBranch("good", "main", "release"); err == nil {
		t.Error("a branch Netlify did not set was taken as set")
	}
}
