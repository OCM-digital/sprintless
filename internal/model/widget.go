package model

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Widget lets another website take requirements for a project from its own
// users: it shows the dialogue with Claude in a frame. The website's server
// holds a key, and asks Sprintless with it for a session per person. The key
// itself is never kept, only what tells it from another.
type Widget struct {
	Open    bool
	KeyHash string   `json:",omitempty"` // the SHA-256 of the key
	KeyEnd  string   `json:",omitempty"` // how the key ends, to recognise it by
	Origins []string `json:",omitempty"` // the websites that may show it, such as https://my.example.com
	// How many times it has been opened. A session is of one opening: what
	// was handed out before the widget was closed does not hold after.
	Opened int `json:",omitempty"`
}

// WidgetView is a project's widget as the people of the project see it.
type WidgetView struct {
	Open    bool     `json:"open"`
	KeyEnd  string   `json:"keyEnd,omitempty"`
	Origins []string `json:"origins"`
}

// The most websites that may show a project's widget.
const MaxWidgetOrigins = 10

// WidgetKeyPrefix starts every key, so one is recognised where it turns up.
const WidgetKeyPrefix = "slw_"

func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// origin returns a website's address as browsers name it: the scheme and the
// host, with nothing after. Only https, or http on the machine itself.
func origin(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(u.Host, " *,;'\"") {
		return "", fmt.Errorf("%q is not the address of a website, such as https://my.example.com: %w", address, ErrInvalid)
	}
	host := u.Hostname()
	local := host == "localhost" || net.ParseIP(host).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", fmt.Errorf("%q: a website that shows the widget is on https: %w", address, ErrInvalid)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// SetWidget opens or closes a project's widget and says which websites may
// show it. The first time it is opened, and when renew asks for it, a new key
// is made and returned: it is shown this once and cannot be read again. A new
// key ends every session made with the old one.
func (s *Store) SetWidget(projectID string, open bool, origins []string, renew bool) (ProjectView, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return ProjectView{}, "", err
	}
	kept := []string{}
	for _, o := range origins {
		if strings.TrimSpace(o) == "" {
			continue
		}
		o, err := origin(o)
		if err != nil {
			return ProjectView{}, "", err
		}
		if !slices.Contains(kept, o) {
			kept = append(kept, o)
		}
	}
	if len(kept) > MaxWidgetOrigins {
		return ProjectView{}, "", fmt.Errorf("At most %d websites can show a project's widget: %w", MaxWidgetOrigins, ErrInvalid)
	}
	if open && len(kept) == 0 {
		return ProjectView{}, "", fmt.Errorf("Say which website shows the widget, such as https://my.example.com: %w", ErrInvalid)
	}
	w := Widget{}
	if p.Widget != nil {
		w = *p.Widget
	}
	if open && !w.Open {
		w.Opened++
	}
	w.Open, w.Origins = open, kept
	key := ""
	if renew || (open && w.KeyHash == "") {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return ProjectView{}, "", err
		}
		key = WidgetKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
		w.KeyHash, w.KeyEnd = keyHash(key), key[len(key)-4:]
	}
	defer s.save()
	p.Widget = &w
	return p.view(), key, nil
}

// WidgetAccess is what a widget's key or session stands for.
type WidgetAccess struct {
	Project string
	Name    string
	// Print tells the key from the ones before it, and this opening of the
	// widget from the ones before. A session carries it, and stops holding
	// when the key is renewed or the widget closed.
	Print   string
	Origins []string
}

func (p *Project) widgetAccess() (WidgetAccess, bool) {
	if p.Widget == nil || !p.Widget.Open || p.Widget.KeyHash == "" {
		return WidgetAccess{}, false
	}
	return WidgetAccess{Project: p.ID, Name: p.Name, Print: fmt.Sprintf("%s.%d", p.Widget.KeyHash[:16], p.Widget.Opened), Origins: slices.Clone(p.Widget.Origins)}, true
}

// WidgetByKey returns the project whose open widget has the key.
func (s *Store) WidgetByKey(key string) (WidgetAccess, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(key, WidgetKeyPrefix) {
		return WidgetAccess{}, false
	}
	given := []byte(keyHash(key))
	var found WidgetAccess
	ok := false
	// Every project is looked at, so the time it takes says nothing.
	for _, p := range s.projects {
		if a, open := p.widgetAccess(); open && subtle.ConstantTimeCompare(given, []byte(p.Widget.KeyHash)) == 1 {
			found, ok = a, true
		}
	}
	return found, ok
}

// WidgetOf returns a project's widget, when it has one that is open.
func (s *Store) WidgetOf(projectID string) (WidgetAccess, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return WidgetAccess{}, false
	}
	return p.widgetAccess()
}

// BacklogEntry is a requirement with the epic it is written under.
type BacklogEntry struct {
	Feature
	Epic string // the epic's title; empty when it is part of none
}

// Backlog is what a project is there for and what has been asked of it.
type Backlog struct {
	Project  string
	Name     string
	Purposes []Purpose
	Entries  []BacklogEntry // in the order they are to be done in
	Epics    []string       // the titles of the epics
}

// Backlog returns a project's purpose and its requirements, done ones too.
func (s *Store) Backlog(projectID string) (Backlog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.project(projectID)
	if err != nil {
		return Backlog{}, err
	}
	b := Backlog{Project: p.ID, Name: p.Name, Purposes: slices.Clone(p.Purposes)}
	epicOf := map[string]string{}
	for _, e := range p.Epics {
		if e.ID == LooseEpic {
			continue
		}
		b.Epics = append(b.Epics, e.Title)
		for _, f := range e.Features {
			epicOf[f.ID] = e.Title
		}
	}
	for _, f := range p.ranked() {
		b.Entries = append(b.Entries, BacklogEntry{Feature: *f, Epic: epicOf[f.ID]})
	}
	return b, nil
}

// Doc is a document of a project: its README, or a file under docs/.
type Doc struct {
	Path string
	Text string
}

// How much of a project's documents is read, and how long what was read is
// gone by before the repository is asked again.
const (
	docsMost    = 120_000 // characters in all
	docMost     = 40_000  // characters of one document
	docsFiles   = 40
	docsHold    = 5 * time.Minute
	docsHoldBad = time.Minute
)

type docsKept struct {
	docs   []Doc
	commit string
	read   time.Time
}

// The kinds of file that are read as documents.
var docKinds = []string{".md", ".mdx", ".markdown", ".txt", ".rst", ".adoc", ".html", ".htm"}

// isDoc reports whether a file in a repository is one of its documents: its
// README, or something written under docs/ or doc/.
func isDoc(path string) bool {
	lower := strings.ToLower(path)
	dot := strings.LastIndex(lower, ".")
	if dot < 0 || !slices.Contains(docKinds, lower[dot:]) {
		return false
	}
	if !strings.Contains(lower, "/") {
		return strings.HasPrefix(lower, "readme.")
	}
	return strings.HasPrefix(lower, "docs/") || strings.HasPrefix(lower, "doc/")
}

// Docs returns a project's documents as they are on its main branch: the
// README first, then what is under docs/, by name, until there is enough.
// When the repository cannot be read, it is what was read before, or nothing:
// the documents are background, and what is asked goes on without them.
func (s *Store) Docs(projectID string) []Doc {
	s.mu.Lock()
	known, ok := s.docs[projectID]
	forge := s.Forge
	s.mu.Unlock()
	if forge == nil {
		if text := demoReadmes[projectID]; text != "" {
			return []Doc{{Path: "README.md", Text: text}}
		}
		return nil
	}
	if ok && time.Since(known.read) < docsHold {
		return known.docs
	}
	keep := func(docs []Doc, commit string, read time.Time) []Doc {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.docs == nil {
			s.docs = map[string]docsKept{}
		}
		s.docs[projectID] = docsKept{docs, commit, read}
		return docs
	}
	// What could not be read is asked for again in a minute, not at once.
	failed := func() []Doc { return keep(known.docs, known.commit, time.Now().Add(docsHoldBad-docsHold)) }
	head, err := forge.Head(projectID)
	if err != nil {
		return failed()
	}
	if ok && head == known.commit {
		return keep(known.docs, head, time.Now())
	}
	tree, err := forge.Tree(projectID, head)
	if err != nil {
		return failed()
	}
	var paths []string
	for path := range tree {
		if isDoc(path) {
			paths = append(paths, path)
		}
	}
	// The README first, then the rest by name.
	slices.SortFunc(paths, func(a, b string) int {
		if x, y := strings.Contains(a, "/"), strings.Contains(b, "/"); x != y {
			if y {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	if len(paths) > docsFiles {
		paths = paths[:docsFiles]
	}
	docs, room := []Doc{}, docsMost
	for _, path := range paths {
		if room <= 0 {
			break
		}
		data, err := forge.Blob(projectID, tree[path].SHA)
		if err != nil {
			return failed()
		}
		if !utf8.Valid(data) {
			continue
		}
		text := string(data)
		if lower := strings.ToLower(path); strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
			text = plainHTML(text)
		}
		text = strings.TrimSpace(text)
		if most := min(docMost, room); len(text) > most {
			text = strings.ToValidUTF8(text[:most], "") + "\n…"
		}
		if text == "" {
			continue
		}
		room -= len(text)
		docs = append(docs, Doc{Path: path, Text: text})
	}
	return keep(docs, head, time.Now())
}

// plainHTML returns the words of a page: without its tags, its scripts and
// its styles.
func plainHTML(page string) string {
	var b strings.Builder
	lower := strings.ToLower(page)
	for at := 0; at < len(page); {
		open := strings.IndexByte(page[at:], '<')
		if open < 0 {
			b.WriteString(page[at:])
			break
		}
		b.WriteString(page[at : at+open])
		at += open
		skipTo := ">"
		for _, tag := range []string{"script", "style"} {
			if strings.HasPrefix(lower[at:], "<"+tag) {
				skipTo = "</" + tag + ">"
			}
		}
		end := strings.Index(lower[at:], skipTo)
		if end < 0 {
			break
		}
		at += end + len(skipTo)
		b.WriteByte(' ')
	}
	text := b.String()
	for _, r := range [][2]string{{"&nbsp;", " "}, {"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", `"`}, {"&#39;", "'"}} {
		text = strings.ReplaceAll(text, r[0], r[1])
	}
	// One blank line at most, and no line that is only spaces.
	var lines []string
	blank := true
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" && blank {
			continue
		}
		blank = line == ""
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
