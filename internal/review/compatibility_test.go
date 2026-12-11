package review

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/model"
)

// bareForge is GitHub with one repository, which has no Makefile.
type bareForge struct {
	model.Forge
	files map[string]string
}

func (f *bareForge) Snapshot(name string) (model.Snapshot, error) {
	return model.Snapshot{ID: name, Name: name, Repo: "org/" + name, Members: []string{"anna"}}, nil
}
func (f *bareForge) Head(name string) (string, error) { return "aaa111", nil }
func (f *bareForge) Tree(name, commit string) (map[string]model.File, error) {
	out := map[string]model.File{}
	for p := range f.files {
		out[p] = model.File{SHA: p, Mode: "100644"}
	}
	return out, nil
}
func (f *bareForge) Blob(name, sha string) ([]byte, error) { return []byte(f.files[sha]), nil }

// reply is one answer of the stand-in for Claude: a file it asks to read, or
// the text it ends with.
type reply struct {
	read string
	text string
}

// scripted stands in for the Messages API: it gives the replies in turn,
// streamed, and keeps what it was sent.
func scripted(t *testing.T, replies []reply, sent *[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &body)
		n := len(*sent)
		*sent = append(*sent, body)
		if n >= len(replies) {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"asked too often"}}`, http.StatusBadRequest)
			return
		}
		block, delta, stop := `{"type":"text","text":""}`, "", "end_turn"
		if rep := replies[n]; rep.read != "" {
			input, _ := json.Marshal(map[string]string{"path": rep.read})
			partial, _ := json.Marshal(string(input))
			block = fmt.Sprintf(`{"type":"tool_use","id":"toolu_%d","name":"read_file","input":{}}`, n)
			delta, stop = `{"type":"input_json_delta","partial_json":`+string(partial)+`}`, "tool_use"
		} else {
			text, _ := json.Marshal(rep.text)
			delta = `{"type":"text_delta","text":` + string(text) + `}`
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range [][2]string{
			{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":` + block + `}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":` + delta + `}`},
			{"content_block_stop", `{"type":"content_block_stop","index":0}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"` + stop + `","stop_sequence":null},"usage":{"output_tokens":20}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event[0], event[1])
		}
	}))
}

func bareSource(t *testing.T) *model.Source {
	t.Helper()
	s := &model.Store{Forge: &bareForge{files: map[string]string{
		"package.json":           `{"scripts":{"start":"node server.js","test":"node --test"}}`,
		"server.js":              "require('http')",
		"node_modules/x/main.js": "x",
	}}}
	s.Apply([]string{"anna"}, []model.Repository{{Name: "legacy-api"}}, nil)
	if _, err := s.AddProject("legacy-api", ""); err != nil {
		t.Fatal(err)
	}
	src, err := s.CompatibilitySource("legacy-api")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func proposal(makefile string) string {
	out, _ := json.Marshal(model.Proposal{
		Summary: "A Node server.", Notes: []string{"Nothing was run."},
		Files: []model.ProposedFile{{Path: "Makefile", Content: makefile, Why: "The targets."}},
	})
	return string(out)
}

const wholeMakefile = "setup:\n\tnpm ci\nup:\n\tnpm start\ntest-unit:\n\tnpm test\npackage:\n\tnpm pack\n"

func TestClaudeReadsTheRepositoryAndSuggests(t *testing.T) {
	var sent []map[string]any
	// Claude reads a file, asks for one that is not there, answers with a
	// Makefile that lacks targets, and then with a whole one.
	server := scripted(t, []reply{
		{read: "package.json"}, {read: "yarn.lock"},
		{text: proposal("setup:\n\tnpm ci\n")}, {text: proposal(wholeMakefile)},
	}, &sent)
	defer server.Close()

	var steps []string
	sug, err := SuggestCompatibility(context.Background(), "sk-test", bareSource(t), "We deploy the tarball.", func(s string) { steps = append(steps, s) },
		option.WithBaseURL(server.URL), option.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(sug.Files) != 1 || sug.Files[0].After != wholeMakefile || !sug.Files[0].New || sug.Commit != "aaa111" || sug.Summary != "A Node server." {
		t.Fatalf("suggestion: %+v", sug)
	}
	if len(sent) != 4 {
		t.Fatalf("Claude was asked %d times", len(sent))
	}
	if !strings.Contains(strings.Join(steps, "\n"), "Claude is reading package.json") {
		t.Errorf("steps: %v", steps)
	}

	first, _ := json.Marshal(sent[0]["messages"])
	for _, want := range []string{"org/legacy-api", "package.json", "server.js", "We deploy the tarball.", "1 more files are not listed"} {
		if !strings.Contains(string(first), want) {
			t.Errorf("the first message lacks %q: %s", want, first)
		}
	}
	if strings.Contains(string(first), "node_modules/x") {
		t.Errorf("fetched packages are listed: %s", first)
	}
	// What Claude asked to read came back to it, and so did what was wrong.
	last, _ := json.Marshal(sent[3]["messages"])
	for _, want := range []string{`node --test`, "There is no file at that path", `"is_error":true`, "would still lack: up, test-\\u003cname\\u003e, package"} {
		if !strings.Contains(string(last), want) {
			t.Errorf("the last request lacks %q: %s", want, last)
		}
	}
}

func TestSuggestionThatStaysWrongIsGivenUp(t *testing.T) {
	var sent []map[string]any
	bad := reply{text: proposal("setup:\n\tnpm ci\n")}
	server := scripted(t, []reply{bad, bad, bad, bad}, &sent)
	defer server.Close()
	_, err := SuggestCompatibility(context.Background(), "sk-test", bareSource(t), "", nil, option.WithBaseURL(server.URL), option.WithMaxRetries(0))
	if err == nil || !strings.Contains(err.Error(), "cannot be used") || len(sent) != 3 {
		t.Fatalf("after %d answers: %v", len(sent), err)
	}
}
