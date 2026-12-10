package coder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/link"
)

// folder stands in for the machine: the files of a project, in memory.
type folder map[string]string

func (f folder) Open(string, any) (*link.Stream, error) { return nil, errors.New("not here") }

func (f folder) Call(_ context.Context, op string, args, out any) error {
	a := args.(map[string]any)
	path, _ := a["path"].(string)
	reply := func(v any) error {
		if out == nil {
			return nil
		}
		data, _ := json.Marshal(v)
		return json.Unmarshal(data, out)
	}
	switch op {
	case "fs.read":
		content, ok := f[path]
		return reply(map[string]any{"content": []byte(content), "hash": "h" + content, "missing": !ok})
	case "fs.write":
		if base, _ := a["base"].(string); base != "" && base != "h"+f[path] {
			return errors.New("conflict")
		}
		f[path] = string(a["content"].([]byte))
		return reply(map[string]string{"hash": "h" + f[path]})
	}
	return fmt.Errorf("no %s here", op)
}

// claude answers like the Messages API: each request gets the next of the
// answers, as a stream. What was sent is kept.
func claude(t *testing.T, sent *[]map[string]any, answers ...[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &body)
		n := len(*sent)
		*sent = append(*sent, body)
		if n >= len(answers) {
			http.Error(w, "nothing more to say", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		stop := "end_turn"
		send := func(kind string, v map[string]any) {
			v["type"] = kind
			line, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, line)
		}
		send("message_start", map[string]any{"message": map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": Model, "content": []any{},
			"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
		}})
		for i, block := range answers[n] {
			if block["type"] == "tool_use" {
				stop = "tool_use"
				input, _ := json.Marshal(block["input"])
				send("content_block_start", map[string]any{"index": i, "content_block": map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}})
				send("content_block_delta", map[string]any{"index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input)}})
			} else {
				send("content_block_start", map[string]any{"index": i, "content_block": map[string]any{"type": "text", "text": ""}})
				send("content_block_delta", map[string]any{"index": i, "delta": map[string]any{"type": "text_delta", "text": block["text"]}})
			}
			send("content_block_stop", map[string]any{"index": i})
		}
		send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": 5}})
		send("message_stop", map[string]any{})
	}))
}

// wait returns the chat once Claude has finished.
func wait(t *testing.T, c *Chat) State {
	t.Helper()
	for range 500 {
		if s := c.State(); !s.Running {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Claude never finished")
	return State{}
}

func TestClaudeChangesAFileThroughTheMachine(t *testing.T) {
	var sent []map[string]any
	api := claude(t, &sent,
		[]map[string]any{
			{"type": "text", "text": "I will fix the greeting."},
			{"type": "tool_use", "id": "tu_1", "name": "edit_file", "input": map[string]any{"path": "hello.txt", "old_text": "helo", "new_text": "hello"}},
			{"type": "tool_use", "id": "tu_2", "name": "edit_file", "input": map[string]any{"path": "hello.txt", "old_text": "not there", "new_text": "x"}},
		},
		[]map[string]any{{"type": "text", "text": "Fixed the greeting in `hello.txt`."}},
	)
	defer api.Close()
	files := folder{"hello.txt": "helo world\n"}
	c := &Chat{}
	ask := Ask{Engine: EnginePlatform, Text: "fix the greeting", Project: "shop", Machine: files, Key: "k", About: "The project is Shop.",
		Options: []option.RequestOption{option.WithBaseURL(api.URL), option.WithMaxRetries(0)}}
	if err := c.Send(ask); err != nil {
		t.Fatal(err)
	}
	state := wait(t, c)
	if files["hello.txt"] != "hello world\n" {
		t.Errorf("the file holds %q", files["hello.txt"])
	}
	if len(state.Turns) != 2 || state.Turns[1].Error != "" {
		t.Fatalf("the chat is %+v", state.Turns)
	}
	var said []string
	for _, p := range state.Turns[1].Parts {
		switch {
		case p.Kind == "text":
			said = append(said, p.Text)
		case p.Failed:
			said = append(said, "failed "+p.Name+" "+p.Detail)
		default:
			said = append(said, p.Name+" "+p.Detail)
		}
	}
	want := []string{"I will fix the greeting.", "Edit hello.txt", "failed Edit hello.txt", "\n\nFixed the greeting in `hello.txt`."}
	if strings.Join(said, "|") != strings.Join(want, "|") {
		t.Errorf("the chat shows %q, want %q", said, want)
	}
	// The second request carries what the tools returned, both in one message.
	if len(sent) != 2 {
		t.Fatalf("%d requests were sent", len(sent))
	}
	messages := sent[1]["messages"].([]any)
	results := messages[len(messages)-1].(map[string]any)["content"].([]any)
	if len(results) != 2 || results[0].(map[string]any)["tool_use_id"] != "tu_1" || results[1].(map[string]any)["is_error"] != true {
		t.Errorf("the results sent back are %v", results)
	}
	if sent[0]["model"] != Model || sent[0]["fallbacks"] == nil {
		t.Errorf("the request asks %v with fallbacks %v", sent[0]["model"], sent[0]["fallbacks"])
	}

	// The next thing asked comes after everything said so far.
	sent = sent[:1]
	_ = c.Send(Ask{Engine: EnginePlatform, Text: "thanks", Project: "shop", Machine: files, Key: "k", Options: ask.Options})
	wait(t, c)
	if n := len(sent[1]["messages"].([]any)); n != 5 {
		t.Errorf("the follow-up carries %d messages, want 5", n)
	}
}

func TestAnotherEngineStartsOver(t *testing.T) {
	var sent []map[string]any
	api := claude(t, &sent, []map[string]any{{"type": "text", "text": "Hello."}})
	defer api.Close()
	c := &Chat{}
	c.emit(Event{Kind: "user", Text: "before"})
	c.emit(Event{Kind: "done"})
	c.engine = EngineClaudeCode
	_ = c.Send(Ask{Engine: EnginePlatform, Text: "hi", Machine: folder{}, Key: "k", Options: []option.RequestOption{option.WithBaseURL(api.URL), option.WithMaxRetries(0)}})
	if state := wait(t, c); len(state.Turns) != 2 || state.Turns[0].Text != "hi" {
		t.Errorf("the chat is %+v", state.Turns)
	}
}
