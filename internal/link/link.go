// Package link is the live line between the Sprintless server and the
// sprintless tool on a machine. The tool dials the server and keeps one
// WebSocket open; the server asks things over it and the tool answers, so a
// machine behind a router can be reached without opening anything on it.
//
// Many things go over the one line at once, each as a stream with a number:
// a question and its answer, a file being watched, a request to the
// project's local server with its body going one way and the response the
// other. Sprintless Coder is built on it.
package link

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Message is one thing said on the line. All of them belong to a stream.
type Message struct {
	ID uint64 `json:"id"`
	// Op opens a stream: what the server asks the tool to do. Args says with what.
	Op   string          `json:"op,omitempty"`
	Args json.RawMessage `json:"args,omitempty"`
	// Body is an answer, or a part of one, as JSON; Data is bytes, such as
	// a piece of a file or of a response. Text says that the bytes are
	// text, where the two are told apart.
	Body json.RawMessage `json:"body,omitempty"`
	Data []byte          `json:"data,omitempty"`
	Text bool            `json:"text,omitempty"`
	// End says this side has no more to say on the stream. Error ends the
	// stream for both sides at once.
	End   bool   `json:"end,omitempty"`
	Error string `json:"error,omitempty"`
}

// The largest message taken, and the largest piece of bytes sent in one.
const (
	maxMessage = 24 << 20
	Chunk      = 256 << 10
)

// ErrClosed is what a stream says when the line it was on is gone.
var ErrClosed = errors.New("the line to the machine is closed")

// Conn is one end of the line.
type Conn struct {
	ws *websocket.Conn
	// Serve is called, on its own goroutine, for every stream the other end
	// opens. Without it they are turned away.
	serve func(*Stream)

	write   sync.Mutex
	mu      sync.Mutex
	streams map[uint64]*Stream
	next    uint64
	closed  chan struct{}
	once    sync.Once
}

// New returns the end of the line on a WebSocket. serve answers the streams
// the other end opens, and may be nil when it opens none.
func New(ws *websocket.Conn, serve func(*Stream)) *Conn {
	ws.SetReadLimit(maxMessage)
	return &Conn{ws: ws, serve: serve, streams: map[uint64]*Stream{}, closed: make(chan struct{})}
}

// Done is closed when the line is gone.
func (c *Conn) Done() <-chan struct{} { return c.closed }

// Close hangs up. Every stream on the line ends.
func (c *Conn) Close() {
	c.once.Do(func() {
		close(c.closed)
		c.ws.Close(websocket.StatusNormalClosure, "")
		c.mu.Lock()
		for _, s := range c.streams {
			s.fail(ErrClosed.Error())
		}
		c.streams = map[uint64]*Stream{}
		c.mu.Unlock()
	})
}

// Run reads what the other end says until the line is gone or ctx is done.
func (c *Conn) Run(ctx context.Context) error {
	defer c.Close()
	// A line that has gone quiet without saying so is found by asking.
	go func() {
		for {
			select {
			case <-c.closed:
				return
			case <-ctx.Done():
				c.Close()
				return
			case <-time.After(20 * time.Second):
				ping, cancel := context.WithTimeout(ctx, 15*time.Second)
				err := c.ws.Ping(ping)
				cancel()
				if err != nil {
					c.Close()
					return
				}
			}
		}
	}()
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			return err
		}
		var m Message
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		c.mu.Lock()
		s := c.streams[m.ID]
		if s == nil && m.Op != "" {
			s = &Stream{conn: c, id: m.ID, Op: m.Op, Args: m.Args, in: make(chan Message, 64), gone: make(chan struct{})}
			c.streams[m.ID] = s
			c.mu.Unlock()
			if c.serve == nil {
				s.Fail("nothing here answers " + m.Op)
				continue
			}
			go c.serve(s)
			if !m.End {
				continue
			}
			m = Message{ID: m.ID, End: true}
		} else {
			c.mu.Unlock()
		}
		if s == nil {
			continue // a stream that is over already
		}
		if m.Error != "" {
			s.fail(m.Error)
			c.forget(s.id)
			continue
		}
		select {
		case s.in <- m:
		case <-s.gone:
		case <-c.closed:
		}
		if m.End {
			s.mu.Lock()
			s.theyEnded = true
			over := s.weEnded
			s.mu.Unlock()
			if over {
				c.forget(s.id)
			}
		}
	}
}

func (c *Conn) forget(id uint64) {
	c.mu.Lock()
	delete(c.streams, id)
	c.mu.Unlock()
}

func (c *Conn) send(m Message) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.write.Lock()
	defer c.write.Unlock()
	select {
	case <-c.closed:
		return ErrClosed
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		go c.Close()
		return ErrClosed
	}
	return nil
}

// Open starts a stream: it asks the other end to do op with args.
func (c *Conn) Open(op string, args any) (*Stream, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	// The two ends count on their own: the one that serves takes the even
	// numbers, the other the odd.
	c.next += 2
	id := c.next
	if c.serve != nil {
		id++
	}
	s := &Stream{conn: c, id: id, Op: op, in: make(chan Message, 64), gone: make(chan struct{})}
	c.streams[id] = s
	c.mu.Unlock()
	if err := c.send(Message{ID: id, Op: op, Args: raw}); err != nil {
		c.forget(id)
		return nil, err
	}
	return s, nil
}

// Call asks one thing and waits for the one answer, which is read into out
// when out is not nil.
func (c *Conn) Call(ctx context.Context, op string, args, out any) error {
	s, err := c.Open(op, args)
	if err != nil {
		return err
	}
	defer s.Cancel()
	if err := s.End(); err != nil {
		return err
	}
	for {
		m, err := s.Recv(ctx)
		if err != nil {
			return err
		}
		if m.Body != nil {
			if out == nil {
				return nil
			}
			return json.Unmarshal(m.Body, out)
		}
		if m.End {
			return nil
		}
	}
}

// Stream is one thing going on over the line.
type Stream struct {
	conn *Conn
	id   uint64
	// What the other end asked for, on a stream it opened.
	Op   string
	Args json.RawMessage

	in   chan Message
	gone chan struct{}

	mu        sync.Mutex
	err       string
	failed    bool
	weEnded   bool
	theyEnded bool
}

// Failed is an error the other end of a stream reported.
type Failed string

func (f Failed) Error() string { return string(f) }

// fail ends the stream because the other end, or the line, said so.
func (s *Stream) fail(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed {
		return
	}
	s.failed, s.err = true, why
	close(s.gone)
}

// Gone is closed when the stream has ended with an error or been cancelled:
// by the other end, by this one, or because the line is gone.
func (s *Stream) Gone() <-chan struct{} { return s.gone }

// Recv returns the next thing the other end said on the stream. A message
// with End is the last one: do not ask again after it. A stream that failed
// returns a Failed error.
func (s *Stream) Recv(ctx context.Context) (Message, error) {
	// What has arrived is read before the stream is found to be gone.
	select {
	case m := <-s.in:
		return m, nil
	default:
	}
	select {
	case m := <-s.in:
		return m, nil
	case <-s.gone:
		s.mu.Lock()
		defer s.mu.Unlock()
		return Message{}, Failed(s.err)
	case <-ctx.Done():
		return Message{}, ctx.Err()
	}
}

func (s *Stream) say(m Message) error {
	s.mu.Lock()
	if s.failed {
		err := s.err
		s.mu.Unlock()
		return Failed(err)
	}
	s.mu.Unlock()
	m.ID = s.id
	return s.conn.send(m)
}

// Reply sends an answer as JSON.
func (s *Stream) Reply(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.say(Message{Body: raw})
}

// Write sends bytes, in pieces when there are many.
func (s *Stream) Write(p []byte) (int, error) {
	for sent := 0; sent < len(p); {
		n := min(len(p)-sent, Chunk)
		if err := s.say(Message{Data: p[sent : sent+n]}); err != nil {
			return sent, err
		}
		sent += n
	}
	return len(p), nil
}

// WriteMessage sends bytes as one piece, and says whether they are text.
func (s *Stream) WriteMessage(p []byte, text bool) error {
	return s.say(Message{Data: p, Text: text})
}

// End says this side has no more to say. The other may still.
func (s *Stream) End() error {
	s.mu.Lock()
	if s.weEnded {
		s.mu.Unlock()
		return nil
	}
	s.weEnded = true
	over := s.theyEnded
	s.mu.Unlock()
	err := s.say(Message{End: true})
	if over {
		s.conn.forget(s.id)
	}
	return err
}

// Fail ends the stream for both sides, with the reason.
func (s *Stream) Fail(why string) {
	if why == "" {
		why = "failed"
	}
	s.say(Message{Error: why})
	s.fail(why)
	s.conn.forget(s.id)
}

// Cancel gives the stream up, if it is not over already. It is safe to call
// when it is.
func (s *Stream) Cancel() {
	s.mu.Lock()
	over := s.failed || (s.weEnded && s.theyEnded)
	s.mu.Unlock()
	if !over {
		s.Fail("cancelled")
	}
}
