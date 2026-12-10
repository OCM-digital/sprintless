package coder

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// line is one line of what Claude Code prints with --output-format
// stream-json: the parts of it the chat shows.
type line struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	IsError   bool   `json:"is_error"`
	Result    string `json:"result"`
	Event     struct {
		Type         string `json:"type"`
		ContentBlock struct {
			Type string `json:"type"`
		} `json:"content_block"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	// Set on what a helper Claude Code started says, which is not shown.
	Parent string `json:"parent_tool_use_id"`
}

type block struct {
	Type    string         `json:"type"`
	Text    string         `json:"text"`
	Name    string         `json:"name"`
	Input   map[string]any `json:"input"`
	IsError bool           `json:"is_error"`
}

// toolDetail says in a few words what a tool of Claude Code was used on.
func toolDetail(input map[string]any) string {
	for _, key := range []string{"file_path", "notebook_path", "path", "command", "pattern", "query", "url", "description", "skill"} {
		if v, ok := input[key].(string); ok && v != "" {
			if key == "file_path" || key == "notebook_path" {
				// The folder is the project's, so its name says enough.
				if rel := tailOf(v, 3); rel != "" {
					v = rel
				}
			}
			if len(v) > 160 {
				v = strings.ToValidUTF8(v[:160], "") + "…"
			}
			return strings.Join(strings.Fields(v), " ")
		}
	}
	return ""
}

// tailOf is the last few parts of a path.
func tailOf(path string, parts int) string {
	all := strings.Split(filepath.ToSlash(path), "/")
	if len(all) <= parts {
		return path
	}
	return "…/" + strings.Join(all[len(all)-parts:], "/")
}

// claudeCode has the sprintless tool on the machine run Claude Code with
// what was asked, and turns what it prints into the chat.
func (c *Chat) claudeCode(ctx context.Context, ask Ask, text string) error {
	c.mu.Lock()
	session := c.session
	c.mu.Unlock()
	s, err := ask.Machine.Open("claude", map[string]string{"project": ask.Project, "prompt": text, "session": session})
	if err != nil {
		return err
	}
	defer s.Cancel()
	if err := s.End(); err != nil {
		return err
	}
	said := false     // whether anything has been said in this answer
	streamed := false // whether what is said comes in pieces as it is written
	for {
		m, err := s.Recv(ctx)
		if err != nil {
			return err
		}
		if len(m.Data) > 0 {
			var l line
			if json.Unmarshal(m.Data, &l) != nil || l.Parent != "" {
				continue
			}
			switch l.Type {
			case "system":
				if l.SessionID != "" {
					c.mu.Lock()
					c.session = l.SessionID
					c.mu.Unlock()
				}
			case "stream_event":
				streamed = true
				switch {
				case l.Event.Type == "content_block_start" && l.Event.ContentBlock.Type == "text" && said:
					c.emit(Event{Kind: "text", Text: "\n\n"})
				case l.Event.Type == "content_block_delta" && l.Event.Delta.Type == "text_delta" && l.Event.Delta.Text != "":
					said = true
					c.emit(Event{Kind: "text", Text: l.Event.Delta.Text})
				}
			case "assistant", "user":
				var blocks []block
				if json.Unmarshal(l.Message.Content, &blocks) != nil {
					continue
				}
				for _, b := range blocks {
					switch {
					case b.Type == "text" && l.Type == "assistant" && !streamed && b.Text != "":
						if said {
							c.emit(Event{Kind: "text", Text: "\n\n"})
						}
						said = true
						c.emit(Event{Kind: "text", Text: b.Text})
					case b.Type == "tool_use":
						c.emit(Event{Kind: "tool", Name: b.Name, Detail: toolDetail(b.Input)})
					case b.Type == "tool_result" && b.IsError:
						c.emit(Event{Kind: "failed"})
					}
				}
			case "result":
				if l.SessionID != "" {
					c.mu.Lock()
					c.session = l.SessionID
					c.mu.Unlock()
				}
				if l.IsError {
					if l.Result == "" {
						l.Result = "Claude Code could not finish: " + l.Subtype
					}
					return errors.New(l.Result)
				}
				if !said && l.Result != "" {
					c.emit(Event{Kind: "text", Text: l.Result})
				}
			}
		}
		if m.End {
			return nil
		}
	}
}
