// Package github connects Sprintless to one GitHub organization. Sprintless
// owns nothing there: repositories, people, issues and pull requests stay on
// GitHub, and this package reads them and asks GitHub to act.
package github

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Client talks to GitHub's API for one organization.
type Client struct {
	Org   string
	Token string
	API   string // https://api.github.com, or a stand-in when testing
	HTTP  *http.Client

	mu     sync.Mutex
	mainOf map[string]string // each repository's main branch
}

// New returns a client for the organization.
func New(org, token string) *Client {
	return &Client{Org: org, Token: token, API: "https://api.github.com", HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// call sends one request. A path that does not exist gives found == false
// instead of an error when the caller can live with that.
func (c *Client) call(method, path string, body, out any) error {
	var payload io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.API+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub does not answer: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		var failure struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		json.Unmarshal(data, &failure)
		text := failure.Message
		for _, e := range failure.Errors {
			if e.Message != "" {
				text += ": " + e.Message
			}
		}
		return &Error{Status: res.StatusCode, Message: text}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// Error is GitHub saying no.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("GitHub says: %s", e.Message) }

func missing(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Status == http.StatusNotFound
}

type issue struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	PullRequest *struct{} `json:"pull_request"`
	SubIssues   struct {
		Total int `json:"total"`
	} `json:"sub_issues_summary"`
}

func (i issue) feature() model.Feature {
	f := model.Feature{ID: fmt.Sprintf("f-%d", i.Number), Title: i.Title, Ref: fmt.Sprintf("#%d", i.Number), Status: "todo"}
	if i.State == "closed" {
		f.Status = "done"
	}
	if len(i.Assignees) > 0 {
		f.Assignee = i.Assignees[0].Login
	}
	return f
}

// A test is a Makefile target called test-<name>.
var testTarget = regexp.MustCompile(`(?m)^test-([a-z0-9][a-z0-9-]*):`)

// Read returns the people in the organization and what every repository in
// it looks like right now.
func (c *Client) Read() (people []string, repos []model.Snapshot, err error) {
	var members []struct {
		Login string `json:"login"`
	}
	if err := c.call("GET", "/orgs/"+c.Org+"/members?per_page=100", nil, &members); err != nil {
		return nil, nil, err
	}
	for _, m := range members {
		people = append(people, m.Login)
	}
	var list []struct {
		Name          string `json:"name"`
		FullName      string `json:"full_name"`
		Archived      bool   `json:"archived"`
		IsTemplate    bool   `json:"is_template"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := c.call("GET", "/orgs/"+c.Org+"/repos?per_page=100&sort=full_name", nil, &list); err != nil {
		return nil, nil, err
	}
	for _, r := range list {
		// A template is what projects are started from, not a project itself.
		if r.Archived || r.IsTemplate {
			continue
		}
		c.mu.Lock()
		if c.mainOf == nil {
			c.mainOf = map[string]string{}
		}
		c.mainOf[r.FullName] = r.DefaultBranch
		c.mu.Unlock()
		snap, err := c.repo(r.Name, r.FullName)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", r.FullName, err)
		}
		repos = append(repos, snap)
	}
	return people, repos, nil
}

func (c *Client) repo(name, full string) (model.Snapshot, error) {
	// A repository is called after-this; a project is shown as "After this".
	title := strings.ReplaceAll(name, "-", " ")
	if title != "" {
		title = strings.ToUpper(title[:1]) + title[1:]
	}
	snap := model.Snapshot{ID: name, Name: title, Repo: full}
	base := "/repos/" + full

	var collaborators []struct {
		Login string `json:"login"`
	}
	if err := c.call("GET", base+"/collaborators?per_page=100", nil, &collaborators); err != nil {
		return snap, err
	}
	for _, m := range collaborators {
		snap.Members = append(snap.Members, m.Login)
	}

	var makefile struct {
		Content string `json:"content"`
	}
	if err := c.call("GET", base+"/contents/Makefile", nil, &makefile); err != nil && !missing(err) {
		return snap, err
	}
	if text, err := decode(makefile.Content); err == nil {
		for _, m := range testTarget.FindAllStringSubmatch(text, -1) {
			snap.Suites = append(snap.Suites, m[1])
		}
	}

	// Issues come with pull requests mixed in; an issue with sub-issues is an epic.
	var all []issue
	if err := c.call("GET", base+"/issues?state=all&per_page=100&sort=created&direction=asc", nil, &all); err != nil {
		return snap, err
	}
	inEpic := map[int]bool{}
	for _, i := range all {
		if i.PullRequest != nil || i.SubIssues.Total == 0 {
			continue
		}
		var subs []issue
		if err := c.call("GET", fmt.Sprintf("%s/issues/%d/sub_issues?per_page=100", base, i.Number), nil, &subs); err != nil {
			return snap, err
		}
		epic := model.Epic{ID: fmt.Sprintf("e-%d", i.Number), Title: i.Title, Ref: fmt.Sprintf("#%d", i.Number), Features: []model.Feature{}}
		for _, s := range subs {
			inEpic[s.Number] = true
			epic.Features = append(epic.Features, s.feature())
		}
		inEpic[i.Number] = true
		snap.Epics = append(snap.Epics, epic)
	}
	loose := model.Epic{ID: "e-none", Title: "Not part of an epic", Features: []model.Feature{}}
	for _, i := range all {
		if i.PullRequest == nil && !inEpic[i.Number] {
			loose.Features = append(loose.Features, i.feature())
		}
	}
	if len(loose.Features) > 0 {
		snap.Epics = append(snap.Epics, loose)
	}

	var pulls []struct {
		Number   int     `json:"number"`
		State    string  `json:"state"`
		MergedAt *string `json:"merged_at"`
	}
	if err := c.call("GET", base+"/pulls?state=closed&per_page=100&sort=updated&direction=desc", nil, &pulls); err != nil {
		return snap, err
	}
	for _, p := range pulls {
		if p.MergedAt != nil {
			snap.Merged = append(snap.Merged, fmt.Sprintf("#%d", p.Number))
		} else {
			snap.Closed = append(snap.Closed, fmt.Sprintf("#%d", p.Number))
		}
	}
	return snap, nil
}

// OpenPullRequest opens a pull request from a pushed branch into the main branch.
func (c *Client) OpenPullRequest(repo, branch, title, body string) (int, error) {
	c.mu.Lock()
	main := c.mainOf[repo]
	c.mu.Unlock()
	if main == "" {
		main = "main"
	}
	var out struct {
		Number int `json:"number"`
	}
	err := c.call("POST", "/repos/"+repo+"/pulls", map[string]any{"title": title, "head": branch, "base": main, "body": body}, &out)
	if e, ok := err.(*Error); ok && e.Status == http.StatusUnprocessableEntity {
		return 0, fmt.Errorf("GitHub will not open a pull request for the branch %s (%s). It must be pushed and have at least one commit that %s does not", branch, e.Message, main)
	}
	return out.Number, err
}

// Merge squashes a pull request into the main branch and removes its branch.
func (c *Client) Merge(repo string, number int) error {
	var pull struct {
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	if err := c.call("GET", fmt.Sprintf("/repos/%s/pulls/%d", repo, number), nil, &pull); err != nil {
		return err
	}
	if err := c.call("PUT", fmt.Sprintf("/repos/%s/pulls/%d/merge", repo, number), map[string]string{"merge_method": "squash"}, nil); err != nil {
		return err
	}
	// The branch has done its job. Not being able to remove it is no reason to stop.
	c.call("DELETE", "/repos/"+repo+"/git/refs/heads/"+pull.Head.Ref, nil, nil)
	return nil
}
