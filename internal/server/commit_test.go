package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/agent"
	"github.com/OCM-digital/sprintless/internal/model"
)

// Work that was never committed is committed with a message Claude writes
// from what has changed, and under the name it was sent with when Claude
// cannot be asked.
func TestCommitWithAWrittenMessage(t *testing.T) {
	store := model.NewDemoStore()
	srv := httptest.NewServer(New(store, nil, nil))
	defer srv.Close()
	c := agent.NewClient(srv.URL, "")
	cfg := agent.Config{Server: srv.URL, User: "Anna", Machine: "test-machine", Root: t.TempDir()}
	if err := c.AddMachine(cfg.User, cfg.Machine); err != nil {
		t.Fatal(err)
	}
	a := &agent.Agent{Config: cfg, Client: c, Log: func(string) {}}
	if _, err := c.Checkout("webshop", cfg.Machine, "suggestions"); err != nil {
		t.Fatal(err)
	}
	if err := a.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.Link(ctx)

	var sent string
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		sent = string(data)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":20},"content":[{"type":"text","text":"{\"subject\":\"Suggest products that go together\",\"body\":\"Adds the list of suggestions.\"}"}]}`))
	}))
	defer claude.Close()
	claudeOptions = []option.RequestOption{option.WithBaseURL(claude.URL), option.WithMaxRetries(0)}
	defer func() { claudeOptions = nil }()
	store.SetAnthropicKey("sk-test")

	folder := a.Workspace("webshop").Dir
	commit := func(file string) (out struct{ Commit, Message, By, Error string }) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, file), []byte("pairs of products\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		// The tool needs a moment to get its line to the server.
		for i := 0; ; i++ {
			req, _ := http.NewRequest("POST", srv.URL+"/api/projects/webshop/coder/test-machine/commit", strings.NewReader(`{"message":"Product suggestions","write":true}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "a browser")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(res.Body)
			res.Body.Close()
			json.Unmarshal(data, &out)
			if res.StatusCode == http.StatusOK {
				return out
			}
			if res.StatusCode != http.StatusConflict || i > 600 {
				t.Fatalf("committing answered %d %s", res.StatusCode, data)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	last := func() string {
		t.Helper()
		out, err := exec.Command("git", "-C", folder, "log", "-1", "--format=%B").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}

	got := commit("suggestions.txt")
	want := "Suggest products that go together\n\nAdds the list of suggestions."
	if got.Message != want || got.By != "Claude" || got.Commit == "" || last() != want {
		t.Errorf("with Claude: %+v, and git has %q", got, last())
	}
	if !strings.Contains(sent, "Product suggestions") || !strings.Contains(sent, "suggestions.txt") || !strings.Contains(sent, "pairs of products") {
		t.Errorf("Claude was not told the change or what differs: %s", sent)
	}

	// When Claude cannot be asked, the work is committed all the same.
	claude.Close()
	got = commit("more.txt")
	if got.Message != "Product suggestions" || got.By != "" || last() != "Product suggestions" {
		t.Errorf("without Claude: %+v, and git has %q", got, last())
	}
}
