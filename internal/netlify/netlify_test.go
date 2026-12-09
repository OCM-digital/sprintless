package netlify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/OCM-digital/sprintless/internal/model"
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
		case "GET /seen/.sprintless/subsites":
			w.Write([]byte(`{"sprintless":"subsites","version":1}`))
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
}
