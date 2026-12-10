// Package coder is the assistant in Sprintless Coder, the editor on the
// website: a chat where a developer asks Claude to change the project they
// have open. Claude answers in one of two ways, which the developer picks:
//
//   - Claude Code on the developer's own machine, started by the sprintless
//     tool there and paid for by whoever is signed in to it;
//   - Claude asked by the Sprintless server, with the Anthropic key an
//     administrator has set. Then the server runs the conversation and has
//     the tool on the machine read and write the files Claude asks for.
//
// Either way the files that change are the ones in the project's folder on
// the machine, on the branch of the change being worked on.
package coder

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/OCM-digital/sprintless/internal/link"
)

// The two ways Claude answers.
const (
	EngineClaudeCode = "claude-code"
	EnginePlatform   = "platform"
)

// Machine is the line to the machine the project's folder is on.
type Machine interface {
	Call(ctx context.Context, op string, args, out any) error
	Open(op string, args any) (*link.Stream, error)
}

// Part is a piece of what Claude answered: something it said, or something
// it did to the project.
type Part struct {
	Kind   string `json:"kind"` // text or tool
	Text   string `json:"text,omitempty"`
	Name   string `json:"name,omitempty"`   // tools: what was done, such as Edit
	Detail string `json:"detail,omitempty"` // tools: to what, such as a file
	Failed bool   `json:"failed,omitempty"`
}

// Turn is one thing said in the chat, by the developer or by Claude.
type Turn struct {
	Role  string `json:"role"` // user or assistant
	Text  string `json:"text,omitempty"`
	Parts []Part `json:"parts,omitempty"`
	Error string `json:"error,omitempty"`
}

// Event is one thing that happens in a chat, as those who watch it are told.
type Event struct {
	// user: the developer said Text. text: Claude said a little more.
	// tool: Claude did Name to Detail. failed: what it did last went wrong.
	// done: Claude has finished, with Error when it could not. reset: the
	// conversation was started over.
	Kind   string `json:"kind"`
	Text   string `json:"text,omitempty"`
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

// State is a chat as it is right now.
type State struct {
	Engine  string `json:"engine,omitempty"`
	Running bool   `json:"running"`
	Turns   []Turn `json:"turns"`
}

// Chat is the conversation about one project on one machine.
type Chat struct {
	mu      sync.Mutex
	engine  string
	turns   []Turn
	running bool
	stop    context.CancelFunc
	subs    map[chan Event]bool

	// What each way of answering remembers of the conversation.
	session string                       // Claude Code's name for it
	history []anthropic.BetaMessageParam // what the server sent and got
}

// State returns the chat as it is.
func (c *Chat) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	turns := slices.Clone(c.turns)
	if turns == nil {
		turns = []Turn{}
	}
	return State{Engine: c.engine, Running: c.running, Turns: turns}
}

// Watch returns what happens in the chat from now on, and a way to stop
// listening.
func (c *Chat) Watch() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	c.mu.Lock()
	if c.subs == nil {
		c.subs = map[chan Event]bool{}
	}
	c.subs[ch] = true
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		delete(c.subs, ch)
		c.mu.Unlock()
	}
}

// emit writes an event into the conversation and tells those who watch.
func (c *Chat) emit(ev Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := func() *Turn {
		if n := len(c.turns); n > 0 && c.turns[n-1].Role == "assistant" {
			return &c.turns[n-1]
		}
		c.turns = append(c.turns, Turn{Role: "assistant"})
		return &c.turns[len(c.turns)-1]
	}
	switch ev.Kind {
	case "user":
		c.turns = append(c.turns, Turn{Role: "user", Text: ev.Text}, Turn{Role: "assistant"})
	case "text":
		t := last()
		if n := len(t.Parts); n > 0 && t.Parts[n-1].Kind == "text" {
			t.Parts[n-1].Text += ev.Text
		} else {
			t.Parts = append(t.Parts, Part{Kind: "text", Text: ev.Text})
		}
	case "tool":
		t := last()
		t.Parts = append(t.Parts, Part{Kind: "tool", Name: ev.Name, Detail: ev.Detail})
	case "failed":
		t := last()
		for i := len(t.Parts) - 1; i >= 0; i-- {
			if t.Parts[i].Kind == "tool" {
				t.Parts[i].Failed = true
				break
			}
		}
	case "done":
		last().Error = ev.Error
		c.running = false
	case "reset":
		c.turns, c.session, c.history = nil, "", nil
	}
	for ch := range c.subs {
		select {
		case ch <- ev:
		default: // one that does not keep up asks for the whole chat again
		}
	}
}

// ErrBusy means Claude is still answering what was asked before.
var ErrBusy = errors.New("Claude is still working on what you asked before. Stop it first, or wait.")

// Ask is what a developer asks Claude in the chat.
type Ask struct {
	Engine  string
	Text    string
	Project string
	Machine Machine
	// Key is the Anthropic key the server asks Claude with, and About what
	// the server tells Claude about the project and the change.
	Key     string
	About   string
	Options []option.RequestOption
}

// Send asks Claude something. It returns at once; the answer comes as events.
func (c *Chat) Send(ask Ask) error {
	text := strings.TrimSpace(ask.Text)
	if text == "" {
		return errors.New("Write what you want Claude to do.")
	}
	if ask.Engine != EngineClaudeCode && ask.Engine != EnginePlatform {
		return errors.New("Pick how Claude is asked: Claude Code on your machine, or the Sprintless server.")
	}
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return ErrBusy
	}
	// The two ways do not know what was said to the other, so picking the
	// other one starts the conversation over.
	restart := c.engine != "" && c.engine != ask.Engine && len(c.turns) > 0
	c.engine, c.running = ask.Engine, true
	ctx, stop := context.WithCancel(context.Background())
	c.stop = stop
	c.mu.Unlock()
	if restart {
		c.emit(Event{Kind: "reset"})
	}
	c.emit(Event{Kind: "user", Text: text})
	go func() {
		defer stop()
		var err error
		if ask.Engine == EngineClaudeCode {
			err = c.claudeCode(ctx, ask, text)
		} else {
			err = c.platform(ctx, ask, text)
		}
		done := Event{Kind: "done"}
		switch {
		case ctx.Err() != nil:
			done.Error = "Stopped."
		case err != nil:
			done.Error = err.Error()
		}
		c.emit(done)
	}()
	return nil
}

// Stop has Claude stop what it is doing. What it has done stays done.
func (c *Chat) Stop() {
	c.mu.Lock()
	stop := c.stop
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
}

// Reset starts the conversation over.
func (c *Chat) Reset() error {
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()
	if running {
		return ErrBusy
	}
	c.emit(Event{Kind: "reset"})
	return nil
}
