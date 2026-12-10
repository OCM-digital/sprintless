package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
	"github.com/OCM-digital/sprintless/internal/server"
)

// Sprintless Coder from the browser's side, against the demo server and a
// real folder: the files are read and written through the tool, a file that
// has become another is not written over, what changes in the folder is
// told as it happens, and the project's local server is seen under its name
// on the preview domain.
func TestCoderWorksOnTheFolder(t *testing.T) {
	srv := httptest.NewServer(server.NewWith(model.NewDemoStore(), nil, nil, server.Options{PreviewDomain: "preview.test"}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	cfg := Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Config: cfg, Client: c, Log: func(string) {}}
	if _, err := c.Checkout("webshop", cfg.Machine, "suggestions"); err != nil {
		t.Fatal(err)
	}
	if err := a.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.Link(ctx)

	at := srv.URL + "/api/projects/webshop/coder/test-machine"
	ask := func(method, path, body string, out any) int {
		t.Helper()
		req, _ := http.NewRequest(method, at+path, strings.NewReader(body))
		req.Header.Set("User-Agent", "a browser")
		if strings.HasPrefix(body, "{") {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatalf("%s %s answered %s", method, path, data)
			}
		}
		return res.StatusCode
	}
	// The tool needs a moment to get its line to the server.
	var tree struct {
		Branch string `json:"branch"`
		Files  []struct{ Path, Status string }
	}
	for i := 0; ; i++ {
		var problem struct{ Error string }
		code := ask("GET", "/tree", "", &problem)
		if code == http.StatusOK {
			ask("GET", "/tree", "", &tree)
			break
		}
		if i > 600 {
			t.Fatalf("the machine never answered: %d %s", code, problem.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if tree.Branch == "" {
		t.Errorf("the folder is on %q", tree.Branch)
	}

	// What happens in the folder is told as it happens.
	watch, _ := http.NewRequest("GET", at+"/events", nil)
	watch.Header.Set("User-Agent", "a browser")
	events, err := http.DefaultClient.Do(watch)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Body.Close()
	told := make(chan string, 64)
	go func() {
		lines := bufio.NewScanner(events.Body)
		lines.Buffer(nil, 1<<20)
		kind := ""
		for lines.Scan() {
			if k, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
				kind = k
			} else if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				told <- kind + " " + data
			}
		}
	}()
	waitFor := func(what string) {
		t.Helper()
		for {
			select {
			case line := <-told:
				if strings.Contains(line, what) {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("was never told %s", what)
			}
		}
	}
	waitFor(`"connected":true`)
	waitFor(`folder {"tree"`) // the folder as it is, before anything changes

	var wrote struct{ Hash, Error string }
	if code := ask("PUT", "/file?path=src/app.js", "let a = 1;\n", &wrote); code != http.StatusOK || wrote.Hash == "" {
		t.Fatalf("writing answered %d %+v", code, wrote)
	}
	folder := a.Workspace("webshop").Dir
	if data, _ := os.ReadFile(filepath.Join(folder, "src/app.js")); string(data) != "let a = 1;\n" {
		t.Errorf("the folder holds %q", data)
	}
	waitFor(`"changed":["src/app.js"]`)

	// Changed on the machine since the editor read it: not written over.
	os.WriteFile(filepath.Join(folder, "src/app.js"), []byte("let a = 2;\n"), 0o644)
	if code := ask("PUT", "/file?path=src/app.js&base="+wrote.Hash, "let a = 3;\n", &wrote); code != http.StatusConflict {
		t.Errorf("writing over a changed file answered %d", code)
	}
	var file struct {
		Content string
		Missing bool
	}
	ask("GET", "/file?path=src/app.js", "", &file)
	if file.Content != "let a = 2;\n" {
		t.Errorf("the file reads %q", file.Content)
	}
	// A path that points out of the folder is kept inside it, and what git
	// keeps is not written at all.
	ask("PUT", "/file?path=../outside.txt", "x", nil)
	if _, err := os.Stat(filepath.Join(filepath.Dir(folder), "outside.txt")); err == nil {
		t.Error("a file was written outside the folder")
	}
	if _, err := os.Stat(filepath.Join(folder, "outside.txt")); err != nil {
		t.Errorf("the file did not end up in the folder: %v", err)
	}
	if code := ask("PUT", "/file?path=.git/config", "x", nil); code == http.StatusOK {
		t.Error(".git/config could be written")
	}
	if code := ask("POST", "/rename", `{"from":"src/app.js","to":"src/main.js"}`, nil); code != http.StatusOK {
		t.Errorf("renaming answered %d", code)
	}
	if code := ask("DELETE", "/file?path=src/main.js", "", nil); code != http.StatusOK {
		t.Errorf("deleting answered %d", code)
	}
	// Somebody else's machine is not yours to edit on.
	at = srv.URL + "/api/projects/webshop/coder/nobodys-machine"
	if code := ask("GET", "/tree", "", nil); code != http.StatusForbidden {
		t.Errorf("a machine nobody has answered %d", code)
	}
	at = srv.URL + "/api/projects/webshop/coder/test-machine"

	// The local server, seen through the server and the tool.
	local := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "local says hello to %s on %s", r.URL.Path, r.Host)
	}))
	a.link.mu.Lock()
	port := a.link.ports["webshop"]
	a.link.mu.Unlock()
	listener, err := net.Listen("tcp", strings.Replace(port, "localhost", "127.0.0.1", 1))
	if err != nil {
		t.Skipf("the port the demo project runs on is taken: %v", err)
	}
	local.Listener = listener
	local.Start()
	defer local.Close()
	var preview struct{ URL string }
	ask("GET", "/preview", "", &preview)
	if !strings.Contains(preview.URL, ".preview.test") {
		t.Fatalf("the preview is at %q", preview.URL)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/cart?x=1", nil)
	req.Host = strings.TrimSuffix(strings.TrimPrefix(preview.URL, "http://"), "/")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.HasPrefix(string(body), "local says hello to /cart on ") {
		t.Errorf("the preview answered %d %q", res.StatusCode, body)
	}
}
