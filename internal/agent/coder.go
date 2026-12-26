package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/OCM-digital/sprintless/internal/link"
	"github.com/OCM-digital/sprintless/internal/model"
)

// This is the tool's side of Sprintless Coder, the editor on the website:
// it shows the files of a project's folder, takes what is written in the
// editor, tells when something in the folder changes, passes requests on to
// the project's local server, and runs Claude Code when the developer asks
// for it in the editor's chat.
//
// Everything is asked for by the server over the line the tool keeps open to
// it, and everything stays inside the folders of the projects.

// The largest file the editor is given, and the most files it is shown.
const (
	maxFile  = 2 << 20
	maxFiles = 20_000
)

// linked is what the answers to the server are worked out from. The agent
// sets it as it looks; the line reads it.
type linked struct {
	mu     sync.Mutex
	config Config
	ports  map[string]string // per project: where its local server answers, as host:port on this machine
}

func (l *linked) folder(project string) (Workspace, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if project == "" || strings.ContainsAny(project, `/\`) || project == "." || project == ".." {
		return Workspace{}, fmt.Errorf("%q is not a project", project)
	}
	ws := Workspace{Dir: l.config.Folder(project)}
	if !ws.Exists() {
		return ws, fmt.Errorf("There is no folder for %s on %s yet. Start a change in it first.", project, l.config.Machine)
	}
	return ws, nil
}

// localAddress is where a project's local server answers on this machine,
// from the address of its first environment. Only this machine is ever
// asked, whatever the address says.
func localAddress(p model.ProjectView) string {
	for _, s := range p.Steps {
		if s.Kind != model.StepEnvironment {
			continue
		}
		address := s.URL
		if !strings.Contains(address, "://") {
			address = "http://" + address
		}
		u, err := url.Parse(address)
		if err != nil || u.Port() == "" {
			return ""
		}
		return net.JoinHostPort("localhost", u.Port())
	}
	return ""
}

// note keeps what the line needs to know up to date with what the agent sees.
func (a *Agent) note(projects []model.ProjectView) {
	a.link.mu.Lock()
	defer a.link.mu.Unlock()
	a.link.config = a.Config
	a.link.ports = map[string]string{}
	for _, p := range projects {
		a.link.ports[p.ID] = localAddress(p)
	}
}

// Managed reports whether this tool runs in a development environment the
// Sprintless server itself keeps, where the server looks after the tool.
func Managed() bool { return os.Getenv("SPRINTLESS_MANAGED") != "" }

// Expansion returns the one project this machine works on, when it is an
// expansion machine: one the Sprintless server made somewhere else, for a
// developer and that project. Empty on any other machine.
func Expansion() string { return os.Getenv("SPRINTLESS_EXPANSION") }

// claudeCode reports whether Claude Code is installed on this machine.
func claudeCode() (bool, string) {
	if _, err := exec.LookPath("claude"); err != nil {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "--version").Output()
	if err != nil {
		return false, ""
	}
	return true, strings.TrimSpace(string(out))
}

// Link keeps the line to the server open until ctx is done, and dials again
// when it drops.
func (a *Agent) Link(ctx context.Context) {
	a.link.mu.Lock()
	a.link.config = a.Config
	a.link.mu.Unlock()
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		a.linkOnce(ctx)
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, 15*time.Second)
	}
}

func (a *Agent) linkOnce(ctx context.Context) {
	// The machine says what it can do as it dials.
	hello := link.Hello{Machine: a.Config.Machine, Platform: Platform(), Managed: Managed()}
	hello.Claude, hello.ClaudeVersion = claudeCode()
	ws, err := a.Client.DialLink(ctx, hello)
	if err != nil {
		return
	}
	link.New(ws, a.serve).Run(ctx)
}

// serve answers one thing the server asks.
func (a *Agent) serve(s *link.Stream) {
	defer s.Cancel()
	var err error
	switch s.Op {
	case "fs.tree":
		err = a.fsTree(s)
	case "fs.read":
		err = a.fsRead(s)
	case "fs.write":
		err = a.fsWrite(s)
	case "fs.remove":
		err = a.fsRemove(s)
	case "fs.rename":
		err = a.fsRename(s)
	case "fs.watch":
		err = a.fsWatch(s)
	case "fs.search":
		err = a.fsSearch(s)
	case "git.commit":
		err = a.gitCommit(s)
	case "git.diff":
		err = a.gitDiff(s)
	case "git.discard":
		err = a.gitDiscard(s)
	case "check":
		err = a.runCheck(s)
	case "http":
		err = a.proxyHTTP(s)
	case "ws":
		err = a.proxyWS(s)
	case "claude":
		err = a.runClaude(s)
	default:
		err = fmt.Errorf("this sprintless does not know how to %s. Update it", s.Op)
	}
	if err != nil {
		s.Fail(err.Error())
		return
	}
	s.End()
}

// within returns the place of a file in a project's folder. A path that
// leads out of the folder, or into what git keeps there, is refused.
func within(ws Workspace, name string) (string, error) {
	clean := path.Clean("/" + filepath.ToSlash(name))[1:]
	if clean == "" || clean == "." {
		return "", errors.New("a file needs a name")
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return "", errors.New("what git keeps in .git is not edited here")
	}
	full := filepath.Join(ws.Dir, filepath.FromSlash(clean))
	// A link in the folder must not lead out of it either.
	root, err := filepath.EvalSymlinks(ws.Dir)
	if err != nil {
		return "", err
	}
	for dir := filepath.Dir(full); ; dir = filepath.Dir(dir) {
		real, err := filepath.EvalSymlinks(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
			return "", fmt.Errorf("%s is outside the project's folder", name)
		}
		break
	}
	if info, err := os.Lstat(full); err == nil && info.Mode()&os.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(full)
		if err == nil && real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
			return "", fmt.Errorf("%s is outside the project's folder", name)
		}
	}
	return full, nil
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// tree lists the folder. mtimes, when not nil, is filled with when each file
// was last written and how large it is, for telling what has changed.
func (w Workspace) tree(stamps map[string]string) (link.Tree, error) {
	var t link.Tree
	branch, err := w.Branch()
	if err != nil {
		return t, err
	}
	t.Branch = branch
	// Every file git knows or would take: the ones it is told to leave out,
	// such as node_modules, are not shown.
	out, err := w.gitBytes("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return t, err
	}
	status := map[string]string{}
	if porcelain, err := w.gitBytes("status", "--porcelain", "-z", "--untracked-files=all"); err == nil {
		fields := strings.Split(string(porcelain), "\x00")
		for i := 0; i < len(fields); i++ {
			f := fields[i]
			if len(f) < 4 {
				continue
			}
			code, name := f[:2], f[3:]
			switch {
			case code == "??" || strings.Contains(code, "A"):
				status[name] = "A"
			case strings.Contains(code, "D"):
				status[name] = "D"
			case strings.Contains(code, "R"):
				status[name] = "A"
				i++ // what it was called before follows
			default:
				status[name] = "M"
			}
		}
	}
	seen := map[string]bool{}
	for _, name := range strings.Split(string(out), "\x00") {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		info, err := os.Lstat(filepath.Join(w.Dir, filepath.FromSlash(name)))
		if err != nil {
			continue // deleted, and listed below
		}
		if info.IsDir() {
			continue // another repository inside this one
		}
		if len(t.Files) >= maxFiles {
			t.Truncated = true
			break
		}
		t.Files = append(t.Files, link.TreeFile{Path: name, Status: status[name]})
		if stamps != nil {
			stamps[name] = fmt.Sprintf("%d %d", info.ModTime().UnixNano(), info.Size())
		}
	}
	// A file that was deleted is still shown, struck out, until it is committed.
	for name, code := range status {
		if code == "D" && !seen[name] {
			t.Files = append(t.Files, link.TreeFile{Path: name, Status: "D"})
		}
	}
	sort.Slice(t.Files, func(i, j int) bool { return t.Files[i].Path < t.Files[j].Path })
	t.Unsynced = w.Unsynced()
	return t, nil
}

func (w Workspace) gitBytes(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = w.Dir
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errs.String()))
	}
	return out, nil
}

func args[T any](s *link.Stream) (T, error) {
	var v T
	if err := json.Unmarshal(s.Args, &v); err != nil {
		return v, errors.New("the server asked in a way this sprintless does not understand")
	}
	return v, nil
}

type fileArgs struct {
	Project string `json:"project"`
	Path    string `json:"path"`
	// Ref, when reading, is the commit to read the file as it was in: HEAD.
	Ref string `json:"ref,omitempty"`
	// Content is what to write. Base, when set, is the hash the file had
	// when the editor last saw it: the file is only written if it still has it.
	Content []byte `json:"content,omitempty"`
	Base    string `json:"base,omitempty"`
	To      string `json:"to,omitempty"`
}

func (a *Agent) fsTree(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	t, err := ws.tree(nil)
	if err != nil {
		return err
	}
	return s.Reply(t)
}

func readFile(ws Workspace, name, ref string) (link.File, error) {
	f := link.File{Path: name}
	full, err := within(ws, name)
	if err != nil {
		return f, err
	}
	var data []byte
	if ref != "" {
		if ref != "HEAD" {
			return f, errors.New("only the last commit can be read")
		}
		rel, _ := filepath.Rel(ws.Dir, full)
		if data, err = ws.gitBytes("show", "HEAD:"+filepath.ToSlash(rel)); err != nil {
			f.Missing = true
			return f, nil
		}
	} else {
		info, err := os.Stat(full)
		if errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir() {
			f.Missing = true
			return f, nil
		}
		if err != nil {
			return f, err
		}
		if info.Size() > maxFile {
			f.TooLarge = true
			return f, nil
		}
		if data, err = os.ReadFile(full); err != nil {
			return f, err
		}
	}
	if len(data) > maxFile {
		f.TooLarge = true
		return f, nil
	}
	f.Hash = hashOf(data)
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		f.Binary = true
		return f, nil
	}
	f.Content = data
	return f, nil
}

func (a *Agent) fsRead(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	f, err := readFile(ws, in.Path, in.Ref)
	if err != nil {
		return err
	}
	return s.Reply(f)
}

func writeFile(ws Workspace, name string, content []byte, base string) (string, error) {
	full, err := within(ws, name)
	if err != nil {
		return "", err
	}
	old, err := os.ReadFile(full)
	switch {
	case err == nil && base != "" && hashOf(old) != base:
		return "", errors.New(link.Conflict)
	case err == nil && bytes.Equal(old, content):
		return hashOf(old), nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(full); err == nil {
		mode = info.Mode().Perm()
	}
	// Written in place, so a program that watches the file, as a local
	// server does, sees it change and not come and go.
	if err := os.WriteFile(full, content, mode); err != nil {
		return "", err
	}
	return hashOf(content), nil
}

func (a *Agent) fsWrite(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	hash, err := writeFile(ws, in.Path, in.Content, in.Base)
	if err != nil {
		return err
	}
	return s.Reply(map[string]string{"hash": hash})
}

func (a *Agent) fsRemove(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	full, err := within(ws, in.Path)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(full); err != nil {
		return err
	}
	return s.Reply(struct{}{})
}

func (a *Agent) fsRename(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	from, err := within(ws, in.Path)
	if err != nil {
		return err
	}
	to, err := within(ws, in.To)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("there is already a %s", in.To)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return err
	}
	return s.Reply(struct{}{})
}

// Change is what the tool says when the folder is no longer as it was: the
// files as they are now, and which of them were written or went away.
type Change struct {
	Tree    link.Tree `json:"tree"`
	Changed []string  `json:"changed,omitempty"`
	Removed []string  `json:"removed,omitempty"`
}

// fsWatch tells the server whenever something in the folder changes, until
// the server stops listening. The folder is looked at once a second: that
// needs nothing installed, and works the same on every kind of machine.
func (a *Agent) fsWatch(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	var last map[string]string
	var lastTree []byte
	problem := ""
	for {
		ws, err := a.link.folder(in.Project)
		var t link.Tree
		stamps := map[string]string{}
		if err == nil {
			t, err = ws.tree(stamps)
		}
		if err != nil {
			// A folder that is not there yet may come: say so once and keep looking.
			if err.Error() != problem {
				problem = err.Error()
				if err := s.Reply(map[string]string{"problem": problem}); err != nil {
					return nil
				}
			}
			last, lastTree = nil, nil
		} else {
			problem = ""
			c := Change{Tree: t}
			if last != nil {
				for name, stamp := range stamps {
					if last[name] != stamp {
						c.Changed = append(c.Changed, name)
					}
				}
				for name := range last {
					if _, still := stamps[name]; !still {
						c.Removed = append(c.Removed, name)
					}
				}
				sort.Strings(c.Changed)
				sort.Strings(c.Removed)
			}
			now, _ := json.Marshal(t)
			if last == nil || len(c.Changed)+len(c.Removed) > 0 || !bytes.Equal(now, lastTree) {
				if err := s.Reply(c); err != nil {
					return nil
				}
			}
			last, lastTree = stamps, now
		}
		select {
		case <-s.Gone():
			return nil
		case <-time.After(time.Second):
		}
	}
}

func (a *Agent) fsSearch(s *link.Stream) error {
	in, err := args[struct {
		Project string `json:"project"`
		Query   string `json:"query"`
		Regexp  bool   `json:"regexp"`
	}](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	if strings.TrimSpace(in.Query) == "" {
		return errors.New("say what to search for")
	}
	kind := "--fixed-strings"
	if in.Regexp {
		kind = "--extended-regexp"
	}
	cmd := exec.Command("git", "grep", "--untracked", "-I", "-n", "-i", "--null", kind, "-e", in.Query)
	cmd.Dir = ws.Dir
	out, _ := cmd.Output() // nothing found is an error to git, and an empty list here
	matches := []link.Match{}
	for _, line := range strings.Split(string(out), "\n") {
		name, rest, ok := strings.Cut(line, "\x00")
		number, text, ok2 := strings.Cut(rest, "\x00")
		if !ok || !ok2 {
			continue
		}
		var n int
		fmt.Sscan(number, &n)
		if len(text) > 300 {
			text = strings.ToValidUTF8(text[:300], "") + "…"
		}
		matches = append(matches, link.Match{Path: name, Line: n, Text: text})
		if len(matches) >= 500 {
			break
		}
	}
	return s.Reply(matches)
}

// gitCommit commits everything that has changed in the folder. The agent
// pushes it and runs the checks on it, as with any commit.
func (a *Agent) gitCommit(s *link.Stream) error {
	in, err := args[struct {
		Project string `json:"project"`
		Message string `json:"message"`
	}](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	if strings.TrimSpace(in.Message) == "" {
		return errors.New("a commit needs a message")
	}
	if ws.changed() == 0 {
		return errors.New("nothing has changed since the last commit")
	}
	if _, err := ws.git("add", "--all"); err != nil {
		return err
	}
	commit := []string{"commit", "--quiet", "-m", in.Message}
	// A machine where git has not been told who its developer is.
	if name, _ := ws.git("config", "user.name"); name == "" {
		commit = append([]string{"-c", "user.name=" + a.Config.User, "-c", "user.email=" + a.Config.User + "@users.noreply.github.com"}, commit...)
	}
	if _, err := ws.git(commit...); err != nil {
		return err
	}
	return s.Reply(map[string]string{"commit": ws.Head()})
}

// How much of what is not committed is told: enough to say what it is, and
// no more than is read in a moment.
const diffKept = 60_000

// gitDiff tells what a commit made now would hold: the files that have
// changed, how those git knows differ from the last commit, and the start of
// those it does not know yet. It is what a commit message is written from.
func (a *Agent) gitDiff(s *link.Stream) error {
	in, err := args[struct {
		Project string `json:"project"`
	}](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	return s.Reply(map[string]string{"diff": ws.uncommitted()})
}

// uncommitted is the text of what differs from the last commit, empty when
// nothing does.
func (w Workspace) uncommitted() string {
	status, _ := w.git("status", "--porcelain", "--untracked-files=all")
	if status == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Files:\n" + status + "\n")
	if diff, err := w.git("diff", "HEAD", "--no-color", "--no-ext-diff"); err == nil && diff != "" {
		b.WriteString("\n" + diff + "\n")
	}
	for _, line := range strings.Split(status, "\n") {
		name, ok := strings.CutPrefix(line, "?? ")
		if !ok || b.Len() >= diffKept {
			continue
		}
		// A name git had to quote, or a file that is not text, is only named.
		data, err := os.ReadFile(filepath.Join(w.Dir, filepath.FromSlash(name)))
		if err != nil || !utf8.Valid(data) {
			continue
		}
		if len(data) > 4000 {
			data = append([]byte(strings.ToValidUTF8(string(data[:4000]), "")), "\n…"...)
		}
		fmt.Fprintf(&b, "\nNew file %s:\n%s\n", name, data)
	}
	text := b.String()
	if len(text) > diffKept {
		text = strings.ToValidUTF8(text[:diffKept], "") + "\n…"
	}
	return text
}

// gitDiscard puts one file back as it was in the last commit.
func (a *Agent) gitDiscard(s *link.Stream) error {
	in, err := args[fileArgs](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	full, err := within(ws, in.Path)
	if err != nil {
		return err
	}
	rel, _ := filepath.Rel(ws.Dir, full)
	if _, err := ws.git("ls-files", "--error-unmatch", "--", rel); err != nil {
		// Git never had it: putting it back is taking it away.
		return errors.Join(os.Remove(full), s.Reply(struct{}{}))
	}
	if _, err := ws.git("checkout", "HEAD", "--", rel); err != nil {
		return err
	}
	return s.Reply(struct{}{})
}

// runCheck runs one of the project's tests, make test-<name>, and says how
// it went. The editor's assistant uses it to see whether what it wrote works.
func (a *Agent) runCheck(s *link.Stream) error {
	in, err := args[struct {
		Project string `json:"project"`
		Name    string `json:"name"`
	}](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	if in.Name == "" || strings.ContainsFunc(in.Name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	}) {
		return fmt.Errorf("%q is not the name of a test", in.Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-s.Gone():
			cancel()
		case <-ctx.Done():
		}
	}()
	passed, summary, log := ws.RunSuite(ctx, in.Name, "")
	return s.Reply(map[string]any{"passed": passed, "summary": summary, "log": log})
}

// Hop-by-hop headers, which belong to one connection and are not passed on.
var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// proxyArgs is a request to a project's local server, as the server passes
// it on from a browser.
type proxyArgs struct {
	Project string      `json:"project"`
	Method  string      `json:"method"`
	Path    string      `json:"path"` // with the query
	Header  http.Header `json:"header"`
	// Origin is the address the browser sees the local server at, such as
	// https://abc.preview.example.com. The local server is told it is asked
	// at its own address, and what it answers is put back.
	Origin    string   `json:"origin"`
	Protocols []string `json:"protocols,omitempty"`
}

func (a *Agent) local(project string) (string, error) {
	a.link.mu.Lock()
	defer a.link.mu.Unlock()
	address := a.link.ports[project]
	if address == "" {
		return "", fmt.Errorf("%s has no local environment with an address and a port, such as localhost:4780", project)
	}
	return address, nil
}

// asLocal rewrites the headers that name the address the browser used, so
// the local server sees a request to itself.
func asLocal(h http.Header, origin, local string) http.Header {
	out := http.Header{}
	for name, values := range h {
		if slices.Contains(hopHeaders, http.CanonicalHeaderKey(name)) {
			continue
		}
		for _, v := range values {
			if origin != "" && (name == "Origin" || name == "Referer") {
				v = strings.Replace(v, origin, "http://"+local, 1)
			}
			out.Add(name, v)
		}
	}
	return out
}

// The local server is asked as it is, without following where it points and
// without unpacking what it sends: the browser does both.
var localClient = &http.Client{
	Transport:     &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 5 * time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// proxyHTTP passes one request on to the project's local server and sends
// back what it answers, piece by piece as it comes.
func (a *Agent) proxyHTTP(s *link.Stream) error {
	in, err := args[proxyArgs](s)
	if err != nil {
		return err
	}
	local, err := a.local(in.Project)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(in.Path, "/") {
		return errors.New("not a path")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The body comes in pieces over the line.
	body, feed := io.Pipe()
	go func() {
		for {
			m, err := s.Recv(ctx)
			if err != nil {
				feed.CloseWithError(err)
				cancel()
				return
			}
			if len(m.Data) > 0 {
				if _, err := feed.Write(m.Data); err != nil {
					return
				}
			}
			if m.End {
				feed.Close()
				// The browser going away later still stops the request.
				select {
				case <-s.Gone():
					cancel()
				case <-ctx.Done():
				}
				return
			}
		}
	}()
	req, err := http.NewRequestWithContext(ctx, in.Method, "http://"+local+in.Path, body)
	if err != nil {
		return err
	}
	req.Header = asLocal(in.Header, in.Origin, local)
	req.Host = local
	if length := in.Header.Get("Content-Length"); length != "" {
		fmt.Sscan(length, &req.ContentLength)
	} else if in.Method == "GET" || in.Method == "HEAD" {
		req.Body = http.NoBody
	}
	res, err := localClient.Do(req)
	if err != nil {
		return fmt.Errorf("nothing answers on %s: %w", local, errors.Unwrap(err))
	}
	defer res.Body.Close()
	header := res.Header.Clone()
	for _, name := range hopHeaders {
		header.Del(name)
	}
	if to := header.Get("Location"); to != "" && in.Origin != "" {
		header.Set("Location", strings.Replace(to, "http://"+local, in.Origin, 1))
	}
	if err := s.Reply(map[string]any{"status": res.StatusCode, "header": header}); err != nil {
		return nil
	}
	buf := make([]byte, 64<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			if _, werr := s.Write(buf[:n]); werr != nil {
				return nil
			}
		}
		if err != nil {
			return nil
		}
	}
}

// proxyWS opens a WebSocket to the project's local server, as the page a
// local server serves does to reload itself, and passes messages both ways.
func (a *Agent) proxyWS(s *link.Stream) error {
	in, err := args[proxyArgs](s)
	if err != nil {
		return err
	}
	local, err := a.local(in.Project)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	header := asLocal(in.Header, in.Origin, local)
	for name := range header {
		if strings.HasPrefix(name, "Sec-Websocket-") {
			header.Del(name)
		}
	}
	ws, _, err := websocket.Dial(ctx, "ws://"+local+in.Path, &websocket.DialOptions{HTTPHeader: header, Subprotocols: in.Protocols, Host: local})
	if err != nil {
		return fmt.Errorf("nothing answers on %s: %v", local, err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(-1)
	if err := s.Reply(map[string]string{"protocol": ws.Subprotocol()}); err != nil {
		return nil
	}
	go func() {
		defer cancel()
		for {
			m, err := s.Recv(ctx)
			if err != nil || m.End {
				return
			}
			kind := websocket.MessageBinary
			if m.Text {
				kind = websocket.MessageText
			}
			if ws.Write(ctx, kind, m.Data) != nil {
				return
			}
		}
	}()
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			return nil
		}
		if s.WriteMessage(data, kind == websocket.MessageText) != nil {
			return nil
		}
	}
}

// runClaude runs Claude Code in the project's folder with what the developer
// wrote in the editor's chat, and sends back what it prints, line by line.
// Claude Code may read and edit the files of the project; anything else it
// wants to do, it is not allowed here, since nobody sits at the terminal to
// be asked.
func (a *Agent) runClaude(s *link.Stream) error {
	in, err := args[struct {
		Project string `json:"project"`
		Prompt  string `json:"prompt"`
		// Session is the conversation to go on with, as Claude Code named it.
		Session string `json:"session,omitempty"`
	}](s)
	if err != nil {
		return err
	}
	ws, err := a.link.folder(in.Project)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return fmt.Errorf("Claude Code is not installed on %s", a.Config.Machine)
	}
	argv := []string{"-p", in.Prompt, "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--permission-mode", "acceptEdits"}
	if in.Session != "" {
		argv = append(argv, "--resume", in.Session)
	}
	cmd := exec.Command("claude", argv...)
	cmd.Dir = ws.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	errs := &tail{}
	cmd.Stderr = errs
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-s.Gone(): // stopped in the editor
			syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		case <-done:
		}
	}()
	lines := bufio.NewReaderSize(out, 1<<20)
	for {
		line, err := lines.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if s.WriteMessage(bytes.TrimSpace(line), true) != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	err = cmd.Wait()
	close(done)
	if err != nil {
		if last := errs.lastLine(); last != "" {
			return errors.New(last)
		}
		return fmt.Errorf("Claude Code stopped: %v", err)
	}
	return nil
}
