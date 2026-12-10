package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/backup"
	"github.com/OCM-digital/sprintless/internal/model"
)

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func TestAPI(t *testing.T) {
	h := New(model.NewDemoStore(), nil, nil)

	rec := do(t, h, "GET", "/api/projects", "")
	var projects []model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &projects); err != nil || rec.Code != 200 {
		t.Fatalf("GET projects: %d %v", rec.Code, err)
	}
	if len(projects) != 2 || len(projects[0].Items) != 6 {
		t.Fatalf("unexpected demo data: %d projects", len(projects))
	}

	rec = do(t, h, "GET", "/api/readmes", "")
	var readmes map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &readmes); err != nil || rec.Code != 200 || !strings.HasPrefix(readmes["webshop"], "# Webshop") {
		t.Fatalf("GET readmes: %d %v %v", rec.Code, err, readmes)
	}

	rec = do(t, h, "POST", "/api/projects/webshop/move", `{"requirementId":"visual","gateId":"merge","runsOn":"github"}`)
	var p model.ProjectView
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	merge := p.Steps[3]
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

// A repository that is a folder on this machine stands in for GitHub.
type oneRepo struct{ dir string }

func (o oneRepo) Repositories() ([]string, error) { return []string{"shop"}, nil }
func (o oneRepo) GitRemote(name string) (string, []string, error) {
	return filepath.Join(o.dir, name), nil, nil
}

// The backups are listed, made and fetched through the API, and the days
// they are kept can be set.
func TestBackups(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	src := oneRepo{dir: t.TempDir()}
	for _, args := range [][]string{{"init", "--quiet", "-b", "main", "shop"}, {"-C", "shop", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "start"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = src.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	store := model.NewDemoStore()
	keeper := &backup.Keeper{Dir: t.TempDir(), Source: src, Days: store.BackupDays}
	now := time.Now()
	if err := keeper.Run(now); err != nil {
		t.Fatal(err)
	}
	h := New(store, nil, keeper)
	get := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	date := now.Format("2006-01-02")
	var listed struct {
		Enabled bool
		Keep    int
	}
	rec := get("GET", "/api/backups", "")
	if json.Unmarshal(rec.Body.Bytes(), &listed); !listed.Enabled || listed.Keep != backup.DefaultDays || !strings.Contains(rec.Body.String(), `"date":"`+date+`"`) {
		t.Fatalf("backups = %s", rec.Body)
	}
	if rec := get("GET", "/api/backups/"+date+"/shop.zip", ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" || !bytes.HasPrefix(rec.Body.Bytes(), []byte("PK")) {
		t.Errorf("one repository: %d %v", rec.Code, rec.Header())
	}
	if rec := get("GET", "/api/backups/"+date+".zip", ""); rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("PK")) {
		t.Errorf("the whole day: %d", rec.Code)
	}
	for _, path := range []string{"/api/backups/" + date + "/other.zip", "/api/backups/2000-01-01.zip", "/api/backups/" + date + "/backup.json"} {
		if rec := get("GET", path, ""); rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if rec := get("PUT", "/api/backups/days", `{"days": 0}`); rec.Code != 400 {
		t.Errorf("kept for no days: %d", rec.Code)
	}
	if rec := get("PUT", "/api/backups/days", `{"days": 7}`); rec.Code != 200 || store.BackupDays() != 7 {
		t.Errorf("kept for a week: %d, %d", rec.Code, store.BackupDays())
	}
	// Without real repositories there is nothing to back up.
	if rec := httptest.NewRecorder(); true {
		New(store, nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", "/api/backups", nil))
		if rec.Code != 400 {
			t.Errorf("made-up projects: %d", rec.Code)
		}
	}
}

// A draft of a change comes from its issues without a key, and from Claude
// with one.
func TestChangeDraft(t *testing.T) {
	store := model.NewDemoStore()
	h := New(store, nil, nil)
	var got struct{ Name, About, By, Note string }
	ask := func() {
		t.Helper()
		rec := do(t, h, "POST", "/api/projects/webshop/changes/draft", `{"features":["f-202"]}`)
		got = struct{ Name, About, By, Note string }{}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
			t.Fatalf("draft: %d %s", rec.Code, rec.Body)
		}
	}
	ask()
	if got.Name == "" || got.By != "" {
		t.Errorf("without a key: %+v", got)
	}
	title := got.Name

	var sent string
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		sent = string(data)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":20},"content":[{"type":"text","text":"{\"name\":\"Gift card balance\",\"about\":\"Shows what is left on a gift card.\"}"}]}`))
	}))
	defer claude.Close()
	claudeOptions = []option.RequestOption{option.WithBaseURL(claude.URL), option.WithMaxRetries(0)}
	defer func() { claudeOptions = nil }()
	store.SetAnthropicKey("sk-test")
	ask()
	if got.Name != "Gift card balance" || got.About != "Shows what is left on a gift card." || got.By != "Claude" {
		t.Errorf("with a key: %+v", got)
	}
	if !strings.Contains(sent, title) || !strings.Contains(sent, "json_schema") {
		t.Errorf("the request lacks the issue or the schema: %s", sent)
	}

	// When Claude cannot be asked, the issues still give a draft.
	claude.Close()
	ask()
	if got.Name != title || got.Note == "" {
		t.Errorf("without Claude: %+v", got)
	}
	if rec := do(t, h, "POST", "/api/projects/webshop/changes/draft", `{"features":[]}`); rec.Code == 200 {
		t.Errorf("a draft of nothing: %d", rec.Code)
	}
}

// An administrator names what a request for change is called, and everyone
// is told the name with who they are.
func TestChangeTerm(t *testing.T) {
	h := New(model.NewDemoStore(), nil, nil)
	term := func() string {
		var me struct {
			ChangeTerm string `json:"changeTerm"`
		}
		json.Unmarshal(do(t, h, "GET", "/api/me", "").Body.Bytes(), &me)
		return me.ChangeTerm
	}
	if got := term(); got != "change request" {
		t.Fatalf("before anyone names it: %q", got)
	}
	if rec := do(t, h, "PUT", "/api/settings/change-term", `{"term":"merge request"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"changeTerm":"merge request"`) {
		t.Fatalf("naming it: %d %s", rec.Code, rec.Body)
	}
	if got := term(); got != "merge request" {
		t.Errorf("after it is named: %q", got)
	}
	// The same page says whether only templates made for Sprintless can be started from.
	if rec := do(t, h, "PUT", "/api/settings/sprintless-templates-only", `{"only":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sprintlessTemplatesOnly":true`) {
		t.Fatalf("only templates made for Sprintless: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, "GET", "/api/repositories", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sprintlessTemplatesOnly":true`) {
		t.Fatalf("repositories: %d %s", rec.Code, rec.Body)
	}
}

// The tool is handed out for the server's own kind of machine, with which
// build it is, and refused for one the server has nothing for.
func TestDownloadTheTool(t *testing.T) {
	h := New(model.NewDemoStore(), nil, nil)
	mine := runtime.GOOS + "-" + runtime.GOARCH
	rec := do(t, h, "HEAD", "/download/sprintless?platform="+mine, "")
	if rec.Code != 200 || len(rec.Header().Get(SumHeader)) != 64 {
		t.Fatalf("for %s: %d, sum %q", mine, rec.Code, rec.Header().Get(SumHeader))
	}
	if other := do(t, h, "HEAD", "/download/sprintless", ""); other.Header().Get(SumHeader) != rec.Header().Get(SumHeader) {
		t.Error("without a platform, it is not the server's own")
	}
	if rec := do(t, h, "GET", "/download/sprintless?platform=plan9-mips", ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), "plan9-mips") {
		t.Errorf("for a machine there is none for: %d %s", rec.Code, rec.Body)
	}
	script := do(t, h, "GET", "/install.sh", "").Body.String()
	if !strings.Contains(script, "Darwin) os=darwin") || !strings.Contains(script, "/download/sprintless?platform=$os-$arch") || strings.Contains(script, "{{") {
		t.Errorf("the install script:\n%s", script)
	}
}

// A sprintless tool too old for the server is told so; browsers and newer
// tools are not.
func TestTooOldTool(t *testing.T) {
	h := New(model.NewDemoStore(), nil, nil)
	for agent, want := range map[string]int{"Go-http-client/1.1": 426, "sprintless/0 (linux-amd64)": 426, "sprintless/1 (darwin-arm64)": 200, "Mozilla/5.0": 200} {
		req := httptest.NewRequest("GET", "/api/projects", nil)
		req.Header.Set("User-Agent", agent)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", agent, rec.Code, want)
		}
	}
}
