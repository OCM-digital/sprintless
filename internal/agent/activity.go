package agent

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Activity is what happens on this machine, one line each, in a file beside
// the configuration: what the agent does, whether it runs in the background
// or in an open window, and what the developer does in the window. The
// window shows the end of it.
type Activity struct {
	Path string
	mu   sync.Mutex
}

// How large the file may grow before its older half is let go.
const activityKept = 256 << 10

// OpenActivity returns the activity of this machine.
func OpenActivity() *Activity {
	dir, err := configDir()
	if err != nil {
		return &Activity{}
	}
	return &Activity{Path: filepath.Join(dir, "activity.log")}
}

// Entry is one thing that happened.
type Entry struct {
	At   time.Time
	Text string
}

// Add writes down that something happened just now.
func (a *Activity) Add(text string) {
	if a == nil || a.Path == "" {
		return
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(a.Path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(a.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	f.WriteString(time.Now().Format(time.RFC3339) + " " + text + "\n")
	size, _ := f.Seek(0, io.SeekEnd)
	f.Close()
	if size > activityKept {
		a.trim()
	}
}

// trim keeps the newer half of the file.
func (a *Activity) trim() {
	data, err := os.ReadFile(a.Path)
	if err != nil {
		return
	}
	data = data[len(data)/2:]
	if i := strings.IndexByte(string(data), '\n'); i >= 0 {
		data = data[i+1:]
	}
	if os.WriteFile(a.Path+".new", data, 0o644) == nil {
		os.Rename(a.Path+".new", a.Path)
	}
}

// Last returns the last n things that happened, the newest last.
func (a *Activity) Last(n int) []Entry {
	if a == nil || a.Path == "" || n <= 0 {
		return nil
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	// The end of the file is enough for what fits on a screen.
	if size, err := f.Seek(0, io.SeekEnd); err == nil && size > 64<<10 {
		f.Seek(size-64<<10, io.SeekStart)
	} else {
		f.Seek(0, io.SeekStart)
	}
	var out []Entry
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		stamp, text, ok := strings.Cut(scan.Text(), " ")
		at, err := time.Parse(time.RFC3339, stamp)
		if !ok || err != nil {
			continue // the line the seek landed in the middle of
		}
		out = append(out, Entry{At: at, Text: text})
	}
	return out[max(0, len(out)-n):]
}
