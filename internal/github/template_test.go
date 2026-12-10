package github

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

var starter = fstest.MapFS{
	"Makefile":        {Data: []byte("setup:\n\ttrue\n")},
	"app/page.tsx":    {Data: []byte("export default function Page() {}\n")},
	"public/logo.png": {Data: []byte{0x89, 'P', 'N', 'G', 0xff, 0x00}},
}

// An organization with no template made for Sprintless gets the one that
// comes with it: a private template repository holding the files, with the
// topic that marks it.
func TestStartTemplate(t *testing.T) {
	repos := `[{"name": "webshop", "full_name": "acme/webshop"}, {"name": "old-start", "full_name": "acme/old-start", "is_template": true}]`
	var asked []string
	var tree []map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/members", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, repos) })
	mux.HandleFunc("POST /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("make %v private=%v template=%v started=%v", body["name"], body["private"], body["is_template"], body["auto_init"]))
		fmt.Fprint(w, `{"default_branch": "trunk"}`)
	})
	mux.HandleFunc("POST /repos/acme/start/git/blobs", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		data, _ := base64.StdEncoding.DecodeString(body["content"])
		asked = append(asked, fmt.Sprintf("blob of %d bytes as %s", len(data), body["encoding"]))
		fmt.Fprint(w, `{"sha": "b1"}`)
	})
	empty := true
	mux.HandleFunc("GET /repos/acme/start/git/ref/heads/trunk", func(w http.ResponseWriter, r *http.Request) {
		if empty {
			// The first commit is not there yet.
			empty = false
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"message": "Git Repository is empty."}`)
			return
		}
		fmt.Fprint(w, `{"object": {"sha": "c0"}}`)
	})
	mux.HandleFunc("POST /repos/acme/start/git/trees", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tree []map[string]string `json:"tree"`
			Base string              `json:"base_tree"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		tree = body.Tree
		asked = append(asked, fmt.Sprintf("tree of %d files on %q", len(body.Tree), body.Base))
		fmt.Fprint(w, `{"sha": "t1"}`)
	})
	mux.HandleFunc("POST /repos/acme/start/git/commits", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tree    string   `json:"tree"`
			Parents []string `json:"parents"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("commit %s on %v", body.Tree, body.Parents))
		fmt.Fprint(w, `{"sha": "c1"}`)
	})
	mux.HandleFunc("PATCH /repos/acme/start/git/refs/heads/trunk", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("trunk is %v, forced=%v", body["sha"], body["force"] == true))
	})
	mux.HandleFunc("PUT /repos/acme/start/topics", func(w http.ResponseWriter, r *http.Request) {
		var body map[string][]string
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("topics %v", body["names"]))
	})
	mux.HandleFunc("GET /repos/acme/start/readme", func(w http.ResponseWriter, r *http.Request) {
		// GitHub breaks the encoded text into lines.
		fmt.Fprintf(w, `{"content": "IyBTdGFy\ndCBoZXJlCg==\n"}`)
	})
	mux.HandleFunc("GET /repos/acme/webshop/readme", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL

	made, err := c.StartTemplate("start", "Start here", starter)
	if err != nil || !made {
		t.Fatalf("made = %v, %v; want the template put there", made, err)
	}
	want := []string{
		"make start private=true template=true started=true",
		"blob of 6 bytes as base64",
		`tree of 3 files on ""`,
		"commit t1 on [c0]",
		"trunk is c1, forced=false",
		"topics [sprintless-template]",
	}
	if !slices.Equal(asked, want) {
		t.Errorf("GitHub was asked\n  %q\nwant\n  %q", asked, want)
	}
	got := map[string]string{}
	for _, e := range tree {
		got[e["path"]] = e["content"] + e["sha"]
	}
	if len(got) != 3 || got["Makefile"] != "setup:\n\ttrue\n" || got["public/logo.png"] != "b1" || !strings.HasPrefix(got["app/page.tsx"], "export") {
		t.Errorf("the commit holds %v, want the three files", got)
	}

	// What it says about itself can be read, and one that says nothing is fine.
	if text, err := c.Readme("start"); err != nil || text != "# Start here\n" {
		t.Errorf("readme = %q, %v", text, err)
	}
	if text, err := c.Readme("webshop"); err != nil || text != "" {
		t.Errorf("readme of a repository without one = %q, %v", text, err)
	}

	// It is there now, marked, so nothing more is made.
	repos = `[{"name": "start", "full_name": "acme/start", "is_template": true, "topics": ["sprintless-template"]}]`
	asked = nil
	if made, err := c.StartTemplate("start", "Start here", starter); made || err != nil || len(asked) != 0 {
		t.Errorf("with a template there: made = %v, %v, asked %q; want nothing done", made, err, asked)
	}
	_, list, _ := c.List()
	if len(list) != 1 || !list[0].Template || !list[0].Sprintless {
		t.Errorf("repositories = %+v, want a template made for Sprintless", list)
	}

	// A repository of that name that is something else is left alone: that
	// is how an organization puts a template that comes with Sprintless aside.
	repos = `[{"name": "start", "full_name": "acme/start"}]`
	if made, err := c.StartTemplate("start", "Start here", starter); made || err != nil || len(asked) != 0 {
		t.Errorf("with the name taken: made = %v, %v, asked %q; want it left alone", made, err, asked)
	}

	// An organization's own template does not keep the ones that come with
	// Sprintless out: each is there under its own name.
	repos = `[{"name": "our-way", "full_name": "acme/our-way", "is_template": true, "topics": ["sprintless-template"]}]`
	if made, err := c.StartTemplate("start", "Start here", starter); !made || err != nil {
		t.Errorf("beside the organization's own template: made = %v, %v; want it made", made, err)
	}
}

// Without the right to make repositories, the answer says which right that is.
func TestStartTemplateWithoutTheRight(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/members", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("POST /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message": "Resource not accessible by integration"}`)
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL
	if _, err := c.StartTemplate("start", "Start here", starter); err == nil || !strings.Contains(err.Error(), "Administration") {
		t.Errorf("err = %v, want one that names the permission", err)
	}
}

// A newer Sprintless carries a newer template: what differs is committed to
// the template that came with it, on its main branch, unless somebody else
// has committed there since.
func TestUpdateTemplate(t *testing.T) {
	blob := func(data string) string {
		sum := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data)))
		return hex.EncodeToString(sum[:])
	}
	// The repository has the Makefile as it is carried, an older page, and a
	// page that is carried no more.
	has := fmt.Sprintf(`{"tree": [
		{"path": "Makefile", "mode": "100644", "type": "blob", "sha": %q},
		{"path": "app/page.tsx", "mode": "100644", "type": "blob", "sha": "old"},
		{"path": "app/about/page.tsx", "mode": "100644", "type": "blob", "sha": "gone"}]}`, blob("setup:\n\ttrue\n"))
	message := "Start from the template that comes with Sprintless"
	var asked []string
	var tree []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orgs/acme/members", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[]`) })
	mux.HandleFunc("GET /orgs/acme/repos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name": "start", "full_name": "acme/start", "is_template": true, "topics": ["sprintless-template"]}]`)
	})
	mux.HandleFunc("GET /repos/acme/start/commits/{ref}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"sha": "c1", "commit": {"message": %q, "tree": {"sha": "t1"}}}`, message)
	})
	mux.HandleFunc("GET /repos/acme/start/git/trees/t1", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, has) })
	mux.HandleFunc("POST /repos/acme/start/git/blobs", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"sha": "b1"}`) })
	mux.HandleFunc("POST /repos/acme/start/git/trees", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tree []map[string]any `json:"tree"`
			Base string           `json:"base_tree"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		tree = body.Tree
		asked = append(asked, fmt.Sprintf("tree of %d files on %q", len(body.Tree), body.Base))
		fmt.Fprint(w, `{"sha": "t2"}`)
	})
	mux.HandleFunc("POST /repos/acme/start/git/commits", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Message string   `json:"message"`
			Parents []string `json:"parents"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("commit %q on %v", body.Message, body.Parents))
		fmt.Fprint(w, `{"sha": "c2"}`)
	})
	mux.HandleFunc("PATCH /repos/acme/start/git/refs/heads/main", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		asked = append(asked, fmt.Sprintf("main is %v, forced=%v", body["sha"], body["force"] == true))
	})
	forge := httptest.NewServer(mux)
	defer forge.Close()
	c := New("acme", "token")
	c.API = forge.URL

	updated, err := c.UpdateTemplate("start", starter)
	if err != nil || !updated {
		t.Fatalf("updated = %v, %v; want the template brought up to date", updated, err)
	}
	want := []string{`tree of 3 files on "t1"`, `commit "Update to the template that comes with Sprintless" on [c1]`, "main is c2, forced=false"}
	if !slices.Equal(asked, want) {
		t.Errorf("GitHub was asked\n  %q\nwant\n  %q", asked, want)
	}
	got := map[string]string{}
	for _, e := range tree {
		got[e["path"].(string)] = fmt.Sprint(e["content"], e["sha"])
	}
	// The page is written, the picture added and the old page taken away; the Makefile is as it was.
	if len(got) != 3 || !strings.HasPrefix(got["app/page.tsx"], "export") || got["public/logo.png"] != "<nil>b1" || got["app/about/page.tsx"] != "<nil> <nil>" {
		t.Errorf("the commit holds %v", got)
	}

	// Somebody in the organization has committed to it: it is theirs now.
	message, asked = "Our own front page", nil
	if updated, err := c.UpdateTemplate("start", starter); updated || err != ErrTemplateChanged || len(asked) != 0 {
		t.Errorf("with the organization's own commit: updated = %v, %v, asked %q; want it left alone", updated, err, asked)
	}

	// A template that already holds what is carried is left as it is.
	message = "Update to the template that comes with Sprintless"
	has = fmt.Sprintf(`{"tree": [
		{"path": "Makefile", "mode": "100644", "type": "blob", "sha": %q},
		{"path": "app/page.tsx", "mode": "100644", "type": "blob", "sha": %q},
		{"path": "public/logo.png", "mode": "100644", "type": "blob", "sha": %q}]}`,
		blob("setup:\n\ttrue\n"), blob("export default function Page() {}\n"), blob(string([]byte{0x89, 'P', 'N', 'G', 0xff, 0x00})))
	if updated, err := c.UpdateTemplate("start", starter); updated || err != nil || len(asked) != 0 {
		t.Errorf("with nothing to bring: updated = %v, %v, asked %q", updated, err, asked)
	}
}
