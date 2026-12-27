// Package github connects Sprintless to one GitHub organization. Sprintless
// owns nothing there: repositories, people, issues and pull requests stay on
// GitHub, and this package reads them and asks GitHub to act.
package github

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Client talks to GitHub's API for one organization.
type Client struct {
	Org   string
	Token string // a personal token, when there is no app
	App   *App   // the server's GitHub App, installed on the organization
	API   string // https://api.github.com, or a stand-in when testing
	// Gitea is true when a Gitea stands in for GitHub, as it does when
	// Sprintless itself is being developed. It answers to nearly the same
	// requests; the few that differ ask for this.
	Gitea bool
	HTTP  *http.Client

	mu      sync.Mutex
	mainOf  map[string]string // each repository's main branch
	types   []string          // the organization's issue types, as last asked
	typesAt time.Time         // when they were asked
	granted string            // the app's token for the organization
	until   time.Time         // when that token stops working
}

// New returns a client that acts on the organization as whoever owns the token.
func New(org, token string) *Client {
	return &Client{Org: org, Token: token, API: "https://api.github.com", HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// NewForApp returns a client that acts on the organization as the app
// installed on it.
func NewForApp(org string, app *App) *Client {
	return &Client{Org: org, App: app, API: app.API, HTTP: app.HTTP}
}

// NewForGitea returns a client that acts on an organization in the Gitea at
// the address, as whoever owns the token.
func NewForGitea(address, org, token string) *Client {
	return &Client{Org: org, Token: token, API: strings.TrimRight(address, "/") + "/api/v1", Gitea: true, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// token returns what to sign a request with. The app's token for an
// organization lasts an hour, so a new one is fetched shortly before that.
func (c *Client) token() (string, error) {
	if c.App == nil {
		return c.Token, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Until(c.until) < 5*time.Minute {
		token, until, err := c.App.installationToken(c.Org)
		if err != nil {
			return "", err
		}
		c.granted, c.until = token, until
	}
	return c.granted, nil
}

func (c *Client) call(method, path string, body, out any) error {
	token, err := c.token()
	if err != nil {
		return err
	}
	return send(c.HTTP, method, c.API+path, token, body, out)
}

// Member reports whether the person is a member of the organization.
func (c *Client) Member(login string) (bool, error) {
	err := c.call("GET", "/orgs/"+c.Org+"/members/"+url.PathEscape(login), nil, nil)
	if missing(err) {
		return false, nil
	}
	return err == nil, err
}

// send makes one request to GitHub, signed with the token when there is one.
func send(client *http.Client, method, address, token string, body, out any) error {
	var payload io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, address, payload)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := client.Do(req)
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
		at, _ := http.ParseTime(res.Header.Get("Date"))
		return &Error{Status: res.StatusCode, Message: text, At: at}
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
	// At is what GitHub's clock said when it answered, if it said.
	At time.Time
}

func (e *Error) Error() string { return fmt.Sprintf("GitHub says: %s", e.Message) }

func missing(err error) bool {
	e, ok := err.(*Error)
	return ok && e.Status == http.StatusNotFound
}

type issue struct {
	ID        int64  `json:"id"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	State     string `json:"state"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	Labels []struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	} `json:"labels"`
	Type *struct {
		Name string `json:"name"`
	} `json:"type"`
	Fields []struct {
		Name   string `json:"issue_field_name"`
		Value  any    `json:"value"`
		Option *struct {
			Name string `json:"name"`
		} `json:"single_select_option"`
	} `json:"issue_field_values"`
	PullRequest *struct{} `json:"pull_request"`
	SubIssues   struct {
		Total int `json:"total"`
	} `json:"sub_issues_summary"`
}

func (i issue) feature() model.Feature {
	f := model.Feature{ID: fmt.Sprintf("f-%d", i.Number), Title: i.Title, Ref: fmt.Sprintf("#%d", i.Number), Status: "todo", Body: i.Body}
	if i.State == "closed" {
		f.Status = "done"
	}
	for _, a := range i.Assignees {
		f.Assignees = append(f.Assignees, a.Login)
	}
	if len(f.Assignees) > 0 {
		f.Assignee = f.Assignees[0]
	}
	for _, l := range i.Labels {
		f.Labels = append(f.Labels, model.Label{Name: l.Name, Color: strings.TrimPrefix(l.Color, "#")})
	}
	if i.Type != nil {
		f.Type = i.Type.Name
	} else {
		// Without a type of the organization's, a label says what it is.
		for _, l := range i.Labels {
			if t := typeOfLabel(l.Name); t != "" {
				f.Type = t
				break
			}
		}
	}
	for _, v := range i.Fields {
		if !strings.EqualFold(v.Name, priorityField) {
			continue
		}
		if v.Option != nil {
			f.Priority = v.Option.Name
		} else if text, ok := v.Value.(string); ok {
			f.Priority = text
		}
	}
	return f
}

// What a requirement can be where the organization has no issue types of its
// own, as Gitea never has: a bug or a feature. It is kept as a label on the
// issue, and a label GitHub brings by another name counts as well.
var labelTypes = []struct {
	Type, Label, Color string
	Also               []string
}{
	{Type: "Bug", Label: "bug", Color: "d73a4a"},
	{Type: "Feature", Label: "feature", Color: "a2eeef", Also: []string{"enhancement"}},
}

// typeOfLabel returns the type a label stands for, or nothing.
func typeOfLabel(name string) string {
	for _, t := range labelTypes {
		if strings.EqualFold(name, t.Label) || slices.ContainsFunc(t.Also, func(a string) bool { return strings.EqualFold(name, a) }) {
			return t.Type
		}
	}
	return ""
}

// orgTypes returns the organization's issue types, which are none where it
// has none or the server is not let near them. They are asked for every ten
// minutes at most.
func (c *Client) orgTypes() ([]string, error) {
	if c.Gitea {
		return nil, nil
	}
	c.mu.Lock()
	types, fresh := c.types, !c.typesAt.IsZero() && time.Since(c.typesAt) < 10*time.Minute
	c.mu.Unlock()
	if fresh {
		return types, nil
	}
	var got []struct {
		Name    string `json:"name"`
		Enabled *bool  `json:"is_enabled"`
	}
	if err := c.call("GET", "/orgs/"+c.Org+"/issue-types", nil, &got); err != nil && !unavailable(err) {
		return nil, err
	}
	types = nil
	for _, t := range got {
		if t.Enabled == nil || *t.Enabled {
			types = append(types, t.Name)
		}
	}
	c.mu.Lock()
	c.types, c.typesAt = types, time.Now()
	c.mu.Unlock()
	return types, nil
}

// typeLabels returns the labels an issue of a type carries where the type is
// kept as a label: the ones it was given, less any that stand for a type,
// and the label of its own type. That label is the one the repository has
// for the type, and is made when it has none.
func (c *Client) typeLabels(base string, labels []string, issueType string) ([]string, error) {
	out := slices.DeleteFunc(slices.Clone(labels), func(l string) bool { return typeOfLabel(l) != "" })
	if issueType == "" {
		return out, nil
	}
	at := slices.IndexFunc(labelTypes, func(t struct {
		Type, Label, Color string
		Also               []string
	}) bool {
		return strings.EqualFold(t.Type, issueType)
	})
	if at < 0 {
		return nil, fmt.Errorf("a requirement is a bug or a feature here, not %q: %w", issueType, model.ErrInvalid)
	}
	t := labelTypes[at]
	var has []struct {
		Name string `json:"name"`
	}
	if err := c.call("GET", base+"/labels?per_page=100", nil, &has); err != nil {
		return nil, err
	}
	for _, l := range has {
		if typeOfLabel(l.Name) == t.Type {
			return append(out, l.Name), nil
		}
	}
	color := t.Color
	if c.Gitea {
		color = "#" + color
	}
	if err := c.call("POST", base+"/labels", map[string]any{"name": t.Label, "color": color}, nil); err != nil {
		return nil, fmt.Errorf("the label %q could not be made: %w", t.Label, err)
	}
	return append(out, t.Label), nil
}

// The organization's issue field that says how pressing an issue is. GitHub
// brings one by this name; an organization without it has no priorities.
const priorityField = "Priority"

// unavailable is GitHub saying an organization does not have something, or
// that the server is not let near it. Either way there is none to offer.
func unavailable(err error) bool {
	e, ok := err.(*Error)
	return ok && (e.Status == http.StatusNotFound || e.Status == http.StatusForbidden)
}

// priority returns the organization's priority field and what it can be set
// to, the most pressing first. The field is 0 when there is none.
func (c *Client) priority() (field int, options []string, err error) {
	if c.Gitea {
		return 0, nil, nil
	}
	var fields []struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Type    string `json:"data_type"`
		Options []struct {
			Name     string `json:"name"`
			Priority *int   `json:"priority"`
		} `json:"options"`
	}
	if err := c.call("GET", "/orgs/"+c.Org+"/issue-fields", nil, &fields); err != nil {
		if unavailable(err) {
			return 0, nil, nil
		}
		return 0, nil, err
	}
	for _, f := range fields {
		if !strings.EqualFold(f.Name, priorityField) || f.Type != "single_select" {
			continue
		}
		opts := f.Options
		// GitHub numbers the options in the order they are meant to be read.
		slices.SortStableFunc(opts, func(a, b struct {
			Name     string `json:"name"`
			Priority *int   `json:"priority"`
		}) int {
			if a.Priority == nil || b.Priority == nil {
				return 0
			}
			return *a.Priority - *b.Priority
		})
		for _, o := range opts {
			options = append(options, o.Name)
		}
		return f.ID, options, nil
	}
	return 0, nil, nil
}

// IssueOptions returns what an issue in a repository can be given: the people
// it can be assigned to, the repository's labels, and the organization's
// issue types and priorities.
func (c *Client) IssueOptions(name string) (model.IssueOptions, error) {
	o := model.IssueOptions{Assignees: []string{}, Labels: []model.Label{}, Types: []string{}, Priorities: []string{}}
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	var people []struct {
		Login string `json:"login"`
	}
	if err := c.call("GET", base+"/assignees?per_page=100", nil, &people); err != nil {
		return o, err
	}
	for _, p := range people {
		o.Assignees = append(o.Assignees, p.Login)
	}
	var labels []struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := c.call("GET", base+"/labels?per_page=100", nil, &labels); err != nil {
		return o, err
	}
	for _, l := range labels {
		o.Labels = append(o.Labels, model.Label{Name: l.Name, Color: strings.TrimPrefix(l.Color, "#")})
	}
	types, err := c.orgTypes()
	if err != nil {
		return o, err
	}
	if o.Types = append(o.Types, types...); len(types) == 0 {
		// Without types of the organization's, a requirement is a bug or a
		// feature, kept as a label. Those labels are picked as the type.
		for _, t := range labelTypes {
			o.Types = append(o.Types, t.Type)
		}
		o.Labels = slices.DeleteFunc(o.Labels, func(l model.Label) bool { return typeOfLabel(l.Name) != "" })
	}
	if c.Gitea {
		// Gitea has no issue fields.
		return o, nil
	}
	_, priorities, err := c.priority()
	if err != nil {
		return o, err
	}
	o.Priorities = append(o.Priorities, priorities...)
	return o, nil
}

// CreateIssue makes an issue in a repository and returns it as GitHub has it.
func (c *Client) CreateIssue(name string, n model.NewIssue) (model.Feature, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	if c.Gitea && n.Parent > 0 {
		return model.Feature{}, fmt.Errorf("Gitea has no sub-issues, so a requirement cannot be written under an epic here: %w", model.ErrInvalid)
	}
	text := n.Body
	if n.By != "" {
		// The server makes the issue, so the issue says who asked for it.
		text = strings.TrimSpace(text + "\n\n_Written in Sprintless by @" + n.By + "._")
	}
	body := map[string]any{"title": n.Title, "body": text}
	if len(n.Assignees) > 0 {
		body["assignees"] = n.Assignees
	}
	labels := n.Labels
	if n.Type != "" {
		types, err := c.orgTypes()
		if err != nil {
			return model.Feature{}, err
		}
		if len(types) > 0 {
			body["type"] = n.Type
		} else if labels, err = c.typeLabels(base, labels, n.Type); err != nil {
			return model.Feature{}, err
		}
	}
	if len(labels) > 0 {
		body["labels"] = labels
		if c.Gitea {
			ids, err := c.labelIDs(base, labels)
			if err != nil {
				return model.Feature{}, err
			}
			body["labels"] = ids
		}
	}
	if !c.Gitea && n.Priority != "" {
		field, _, err := c.priority()
		if err != nil {
			return model.Feature{}, err
		}
		if field == 0 {
			return model.Feature{}, fmt.Errorf("%s has no issue field called %s on GitHub: %w", c.Org, priorityField, model.ErrInvalid)
		}
		body["issue_field_values"] = []map[string]any{{"field_id": field, "value": n.Priority}}
	}
	var made issue
	if err := c.call("POST", base+"/issues", body, &made); err != nil {
		if e, ok := err.(*Error); ok && e.Status == http.StatusForbidden {
			return model.Feature{}, fmt.Errorf("%w. Writing an issue takes the repository permission Issues, read and write", err)
		}
		return model.Feature{}, err
	}
	if n.Parent > 0 {
		// Under an epic it is a sub-issue of the issue that is the epic.
		if err := c.call("POST", fmt.Sprintf("%s/issues/%d/sub_issues", base, n.Parent), map[string]any{"sub_issue_id": made.ID}, nil); err != nil {
			return model.Feature{}, fmt.Errorf("the issue #%d was written, but it was not put under #%d: %w", made.Number, n.Parent, err)
		}
	}
	return made.feature(), nil
}

// labelIDs returns the numbers of labels in a repository. Gitea is told
// which labels by their numbers.
func (c *Client) labelIDs(base string, names []string) ([]int, error) {
	var labels []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if err := c.call("GET", base+"/labels?per_page=100", nil, &labels); err != nil {
		return nil, err
	}
	ids := []int{}
	for _, l := range labels {
		if slices.Contains(names, l.Name) {
			ids = append(ids, l.ID)
		}
	}
	return ids, nil
}

// UpdateIssue changes an issue in a repository and returns it as GitHub has
// it. The type and the priority are only touched when they are different, so
// an organization without them is not asked about them.
func (c *Client) UpdateIssue(name string, number int, e model.IssueEdit) (model.Feature, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	at := fmt.Sprintf("%s/issues/%d", base, number)
	refused := func(err error) error {
		if e, ok := err.(*Error); ok && e.Status == http.StatusForbidden {
			return fmt.Errorf("%w. Changing an issue takes the repository permission Issues, read and write", err)
		}
		return err
	}
	state := "open"
	if e.Done {
		state = "closed"
	}
	assignees, labels := e.Assignees, e.Labels
	if assignees == nil {
		assignees = []string{}
	}
	if labels == nil {
		labels = []string{}
	}
	types, err := c.orgTypes()
	if err != nil {
		return model.Feature{}, err
	}
	if len(types) == 0 {
		// The type is one of the labels.
		if labels, err = c.typeLabels(base, labels, e.Type); err != nil {
			return model.Feature{}, err
		}
	}
	body := map[string]any{"title": e.Title, "body": e.Body, "state": state, "assignees": assignees}
	if !c.Gitea {
		body["labels"] = labels
		if len(types) > 0 && e.Type != e.Was.Type {
			body["type"] = nil
			if e.Type != "" {
				body["type"] = e.Type
			}
		}
	}
	var got issue
	if err := c.call("PATCH", at, body, &got); err != nil {
		return model.Feature{}, refused(err)
	}
	f := got.feature()
	if c.Gitea {
		// Gitea takes the labels of an issue on their own, by their numbers.
		ids, err := c.labelIDs(base, labels)
		if err != nil {
			return model.Feature{}, err
		}
		var set []struct {
			Name  string `json:"name"`
			Color string `json:"color"`
		}
		if err := c.call("PUT", at+"/labels", map[string]any{"labels": ids}, &set); err != nil {
			return model.Feature{}, refused(err)
		}
		f.Labels = nil
		for _, l := range set {
			f.Labels = append(f.Labels, model.Label{Name: l.Name, Color: strings.TrimPrefix(l.Color, "#")})
		}
		return f, nil
	}
	if e.Priority != e.Was.Priority {
		field, _, err := c.priority()
		if err != nil {
			return model.Feature{}, err
		}
		if field == 0 {
			return model.Feature{}, fmt.Errorf("%s has no issue field called %s on GitHub: %w", c.Org, priorityField, model.ErrInvalid)
		}
		if e.Priority == "" {
			err = c.call("DELETE", fmt.Sprintf("%s/issue-field-values/%d", at, field), nil, nil)
			if missing(err) {
				err = nil // it had none
			}
		} else {
			err = c.call("POST", at+"/issue-field-values", map[string]any{"issue_field_values": []map[string]any{{"field_id": field, "value": e.Priority}}}, nil)
		}
		if err != nil {
			return model.Feature{}, refused(err)
		}
		f.Priority = e.Priority
	}
	return f, nil
}

// Repositories returns the names of every repository of the organization,
// the archived ones too.
func (c *Client) Repositories() ([]string, error) {
	names := []string{}
	for page := 1; ; page++ {
		var list []struct {
			Name string `json:"name"`
		}
		if err := c.call("GET", fmt.Sprintf("/orgs/%s/repos?per_page=100&page=%d", c.Org, page), nil, &list); err != nil {
			return nil, err
		}
		for _, r := range list {
			names = append(names, r.Name)
		}
		if len(list) < 100 {
			return names, nil
		}
	}
}

// GitRemote returns where git fetches a repository from, and what git needs
// in its environment to be let in. The token is kept out of the address, so
// it is in no list of what runs on the machine and in nothing git prints.
func (c *Client) GitRemote(name string) (string, []string, error) {
	token, err := c.token()
	if err != nil {
		return "", nil, err
	}
	host := "https://github.com"
	if c.Gitea {
		host = strings.TrimSuffix(c.API, "/api/v1")
	}
	as := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return host + "/" + c.Org + "/" + url.PathEscape(name) + ".git", []string{
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic " + as,
	}, nil
}

// GitCredential returns what lets git in to one repository over HTTPS, and
// to that one only: for a development environment on the Sprintless server,
// which fetches and pushes as the app and has no keys of its own. Only the
// server's GitHub App can hand one out.
func (c *Client) GitCredential(name string) (username, password string, err error) {
	if c.App == nil || c.Gitea {
		return "", "", fmt.Errorf("only a server with its own GitHub App lets a development environment in to a repository")
	}
	token, err := c.App.repositoryToken(c.Org, name)
	return "x-access-token", token, err
}

// List returns the people in the organization and the repositories it has.
// A template is what projects are started from, not one that can be a project.
func (c *Client) List() (people []string, repos []model.Repository, err error) {
	var members []struct {
		Login string `json:"login"`
	}
	if err := c.call("GET", "/orgs/"+c.Org+"/members?per_page=100", nil, &members); err != nil {
		return nil, nil, err
	}
	for _, m := range members {
		people = append(people, m.Login)
	}
	type listed struct {
		Name          string   `json:"name"`
		FullName      string   `json:"full_name"`
		Description   string   `json:"description"`
		Archived      bool     `json:"archived"`
		IsTemplate    bool     `json:"is_template"`
		Template      bool     `json:"template"` // what Gitea calls it
		DefaultBranch string   `json:"default_branch"`
		Topics        []string `json:"topics"`
	}
	// An organization with more than a hundred repositories has them on
	// several pages.
	var list []listed
	for page := 1; ; page++ {
		var got []listed
		if err := c.call("GET", fmt.Sprintf("/orgs/%s/repos?per_page=100&sort=full_name&page=%d", c.Org, page), nil, &got); err != nil {
			return nil, nil, err
		}
		list = append(list, got...)
		if len(got) < 100 {
			break
		}
	}
	repos = []model.Repository{}
	for _, r := range list {
		if r.Archived {
			continue
		}
		c.mu.Lock()
		if c.mainOf == nil {
			c.mainOf = map[string]string{}
		}
		c.mainOf[r.FullName] = r.DefaultBranch
		c.mu.Unlock()
		repos = append(repos, model.Repository{
			Name: r.Name, About: r.Description, Template: r.IsTemplate || r.Template,
			Sprintless: slices.Contains(r.Topics, model.TemplateTopic),
		})
	}
	return people, repos, nil
}

// Gone reports whether a repository is no longer in the organization, or no
// longer one the server may see: asked for by name, it is not there. A list
// of the repositories can lack one for other reasons, such as a repository
// that was made a moment ago, so only this says that one is gone.
func (c *Client) Gone(name string) (bool, error) {
	err := c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name), nil, nil)
	if missing(err) {
		return true, nil
	}
	return false, err
}

// Create makes a new private repository in the organization from a template there.
func (c *Client) Create(name, template string) error {
	body := map[string]any{"owner": c.Org, "name": name, "private": true}
	if c.Gitea {
		// Gitea copies nothing from the template unless it is told what.
		body["git_content"] = true
	}
	err := c.call("POST", "/repos/"+c.Org+"/"+url.PathEscape(template)+"/generate", body, nil)
	if err != nil {
		return err
	}
	// GitHub fills the new repository a moment after saying it is made.
	for range 10 {
		if c.call("GET", "/repos/"+c.Org+"/"+name+"/contents/", nil, nil) == nil {
			break
		}
		time.Sleep(time.Second)
	}
	return nil
}

// Archive makes a repository read-only on GitHub. Everything in it is kept,
// and it can be unarchived there.
func (c *Client) Archive(name string) error {
	return administration(c.call("PATCH", "/repos/"+c.Org+"/"+url.PathEscape(name), map[string]any{"archived": true}, nil), "Archiving")
}

// DeleteRepository deletes a repository on GitHub, with everything in it.
// One that is not there is deleted already.
func (c *Client) DeleteRepository(name string) error {
	err := c.call("DELETE", "/repos/"+c.Org+"/"+url.PathEscape(name), nil, nil)
	if missing(err) {
		return nil
	}
	return administration(err, "Deleting")
}

// administration says what GitHub wants when it refuses to archive or
// delete a repository.
func administration(err error, doing string) error {
	if e, ok := err.(*Error); ok && e.Status == http.StatusForbidden {
		return fmt.Errorf("%w. %s a repository takes the GitHub App's repository permission Administration, read and write, and an organization that lets repositories be deleted", err, doing)
	}
	return err
}

// Readme returns what a repository says about itself in its README, or
// nothing when it has none.
func (c *Client) Readme(name string) (string, error) {
	path := "/readme"
	if c.Gitea {
		// Gitea is asked for the file by its name.
		path = "/contents/README.md"
	}
	var file struct {
		Content string `json:"content"`
	}
	err := c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name)+path, nil, &file)
	if missing(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return decode(file.Content)
}

// branch returns a repository's main branch, as GitHub last said.
func (c *Client) branch(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if main := c.mainOf[c.Org+"/"+name]; main != "" {
		return main
	}
	return "main"
}

// commit reads a commit by its SHA or the name of a branch.
func (c *Client) commit(name, ref string) (sha, tree string, err error) {
	var out struct {
		SHA    string `json:"sha"`
		Commit struct {
			Tree struct {
				SHA string `json:"sha"`
			} `json:"tree"`
		} `json:"commit"`
	}
	path := "/commits/"
	if c.Gitea {
		path = "/git/commits/"
	}
	err = c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name)+path+url.PathEscape(ref), nil, &out)
	return out.SHA, out.Commit.Tree.SHA, err
}

// Head returns the latest commit on a repository's main branch.
func (c *Client) Head(name string) (string, error) {
	sha, _, err := c.commit(name, c.branch(name))
	return sha, err
}

// Tree returns the files a repository holds at a commit.
func (c *Client) Tree(name, commit string) (map[string]model.File, error) {
	_, tree, err := c.commit(name, commit)
	if err != nil {
		return nil, err
	}
	files := map[string]model.File{}
	// Gitea hands a large tree out in pages; GitHub gives it whole.
	for page := 1; ; page++ {
		var out struct {
			Tree []struct {
				Path string `json:"path"`
				Mode string `json:"mode"`
				Type string `json:"type"`
				SHA  string `json:"sha"`
			} `json:"tree"`
			Truncated  bool `json:"truncated"`
			TotalCount int  `json:"total_count"`
		}
		if err := c.call("GET", fmt.Sprintf("/repos/%s/%s/git/trees/%s?recursive=true&page=%d", c.Org, url.PathEscape(name), tree, page), nil, &out); err != nil {
			return nil, err
		}
		for _, e := range out.Tree {
			if e.Type == "blob" {
				files[e.Path] = model.File{SHA: e.SHA, Mode: e.Mode}
			}
		}
		if !c.Gitea && out.Truncated {
			return nil, fmt.Errorf("%s holds more files than GitHub lists at once", name)
		}
		if !c.Gitea || !out.Truncated || len(out.Tree) == 0 {
			return files, nil
		}
	}
}

// Blob returns what a file in a repository holds.
func (c *Client) Blob(name, sha string) ([]byte, error) {
	var out struct {
		Content string `json:"content"`
	}
	if err := c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name)+"/git/blobs/"+sha, nil, &out); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
}

// CommitBranch makes a branch in a repository from a commit on its main
// branch, with one commit on it that makes the changes.
func (c *Client) CommitBranch(name, branch, from, message string, changes []model.FileChange) error {
	return c.commitOn(name, branch, from, message, changes)
}

// Commit makes one commit of the changes on a repository's main branch, on
// top of from, which must be its latest commit.
func (c *Client) Commit(name, from, message string, changes []model.FileChange) error {
	return c.commitOn(name, "", from, message, changes)
}

// Organization returns the organization the repositories are in.
func (c *Client) Organization() string { return c.Org }

// commitOn makes one commit of the changes on top of from: on a new branch
// when one is named, and otherwise on the repository's main branch, which
// from must be the head of.
func (c *Client) commitOn(name, branch, from, message string, changes []model.FileChange) error {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	if c.Gitea {
		files := []map[string]string{}
		for _, ch := range changes {
			f := map[string]string{"path": ch.Path, "operation": "create"}
			if ch.Had != "" {
				f["operation"], f["sha"] = "update", ch.Had
			}
			if ch.Remove {
				f["operation"] = "delete"
			} else {
				f["content"] = base64.StdEncoding.EncodeToString(ch.Data)
			}
			files = append(files, f)
		}
		body := map[string]any{"branch": c.branch(name), "message": message, "files": files}
		if branch != "" {
			body["new_branch"] = branch
		}
		return c.call("POST", base+"/contents", body, nil)
	}
	_, tree, err := c.commit(name, from)
	if err != nil {
		return err
	}
	entries := []map[string]any{}
	for _, ch := range changes {
		entry := map[string]any{"path": ch.Path, "mode": ch.Mode, "type": "blob"}
		switch {
		case ch.Remove:
			entry["sha"] = nil
		case utf8.Valid(ch.Data):
			entry["content"] = string(ch.Data)
		default:
			var blob struct {
				SHA string `json:"sha"`
			}
			if err := c.call("POST", base+"/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(ch.Data), "encoding": "base64"}, &blob); err != nil {
				return err
			}
			entry["sha"] = blob.SHA
		}
		entries = append(entries, entry)
	}
	var made, commit struct {
		SHA string `json:"sha"`
	}
	if err := c.call("POST", base+"/git/trees", map[string]any{"base_tree": tree, "tree": entries}, &made); err != nil {
		return err
	}
	if err := c.call("POST", base+"/git/commits", map[string]any{"message": message, "tree": made.SHA, "parents": []string{from}}, &commit); err != nil {
		return err
	}
	if branch == "" {
		// Not forced: a main branch that has moved on in the meantime is left as it is.
		return c.call("PATCH", base+"/git/refs/heads/"+url.PathEscape(c.branch(name)), map[string]any{"sha": commit.SHA}, nil)
	}
	return c.call("POST", base+"/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": commit.SHA}, nil)
}

// What Sprintless writes on the commits it makes in the template that comes
// with it. UpdateTemplate knows its own commits by them.
const (
	templateStarted = "Start from the template that comes with Sprintless"
	templateUpdated = "Update to the template that comes with Sprintless"
)

// ErrTemplateChanged means the organization has changed the template that
// came with Sprintless, so it is theirs to look after from then on.
var ErrTemplateChanged = errors.New("the organization has changed the template itself, so it is left as it is")

// UpdateTemplate brings the template that came with Sprintless up to what
// this Sprintless carries, as one commit on its main branch, and reports
// whether there was something to bring. Projects started from the template
// then show that it has been updated. Only a template that nobody else has
// committed to is touched: the last commit must be one Sprintless made.
func (c *Client) UpdateTemplate(name string, files fs.FS) (bool, error) {
	_, repos, err := c.List()
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(repos, func(r model.Repository) bool { return r.Name == name && r.Template && r.Sprintless }) {
		return false, nil
	}
	head, err := c.Head(name)
	if err != nil {
		return false, err
	}
	has, err := c.Tree(name, head)
	if err != nil {
		return false, err
	}
	var changes []model.FileChange
	carried := map[string]bool{}
	err = fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		carried[path] = true
		// What git calls the file: the SHA-1 of its size and what it holds.
		sum := sha1.Sum(append(fmt.Appendf(nil, "blob %d\x00", len(data)), data...))
		if has[path].SHA != hex.EncodeToString(sum[:]) {
			changes = append(changes, model.FileChange{Path: path, Mode: "100644", Data: data, Had: has[path].SHA})
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	for path, f := range has {
		if !carried[path] {
			changes = append(changes, model.FileChange{Path: path, Remove: true, Had: f.SHA})
		}
	}
	if len(changes) == 0 {
		return false, nil
	}
	var last struct {
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	at := "/commits/"
	if c.Gitea {
		at = "/git/commits/"
	}
	if err := c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name)+at+head, nil, &last); err != nil {
		return false, err
	}
	if m := last.Commit.Message; !strings.HasPrefix(m, templateStarted) && !strings.HasPrefix(m, templateUpdated) {
		return false, ErrTemplateChanged
	}
	slices.SortFunc(changes, func(a, b model.FileChange) int { return strings.Compare(a.Path, b.Path) })
	err = c.commitOn(name, "", head, templateUpdated, changes)
	// Without the permission Workflows the template has no workflow, and
	// goes on without it.
	if e, ok := err.(*Error); ok && strings.Contains(strings.ToLower(e.Message), "workflow") {
		changes = slices.DeleteFunc(changes, func(ch model.FileChange) bool { return strings.HasPrefix(ch.Path, ".github/workflows/") })
		if len(changes) == 0 {
			return false, nil
		}
		err = c.commitOn(name, "", head, templateUpdated, changes)
	}
	return err == nil, err
}

// StartedFrom tells which template of the organization a repository was
// made from, and which commit the template was at then, as GitHub remembers
// it. Both are empty for a repository that was not made from one.
func (c *Client) StartedFrom(name string) (template, commit string, err error) {
	if c.Gitea {
		return "", "", nil // Gitea does not say what a repository was made from
	}
	var repo struct {
		CreatedAt string `json:"created_at"`
		Template  *struct {
			Name  string `json:"name"`
			Owner struct {
				Login string `json:"login"`
			} `json:"owner"`
		} `json:"template_repository"`
	}
	if err := c.call("GET", "/repos/"+c.Org+"/"+url.PathEscape(name), nil, &repo); err != nil {
		return "", "", err
	}
	if repo.Template == nil || !strings.EqualFold(repo.Template.Owner.Login, c.Org) || repo.CreatedAt == "" {
		return "", "", nil
	}
	// The template as it was when the repository was made of it.
	var then []struct {
		SHA string `json:"sha"`
	}
	at := "/repos/" + c.Org + "/" + url.PathEscape(repo.Template.Name) + "/commits?per_page=1&until=" + url.QueryEscape(repo.CreatedAt)
	if err := c.call("GET", at, nil, &then); err != nil || len(then) == 0 {
		return "", "", err
	}
	return repo.Template.Name, then[0].SHA, nil
}

// StartTemplate puts a template that comes with Sprintless in an
// organization that has no repository of its name, so there is always
// something to start a project from. It reports whether it did. A repository
// of that name is left as it is, whatever it is: an organization that does
// not want the template keeps the repository and takes the topic off it.
func (c *Client) StartTemplate(name, about string, files fs.FS) (bool, error) {
	_, repos, err := c.List()
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(repos, func(r model.Repository) bool { return r.Name == name }) {
		return false, nil
	}
	return true, c.CreateTemplate(name, about, files)
}

// CreateTemplate makes a private template repository in the organization out
// of the files, and gives it the topic that says it is made for Sprintless. The topic comes last: a repository without it was not finished.
func (c *Client) CreateTemplate(name, about string, files fs.FS) error {
	type file struct {
		path string
		data []byte
	}
	var all []file
	err := fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, path)
		all = append(all, file{path, data})
		return err
	})
	if err != nil {
		return err
	}
	const message = templateStarted
	base := "/repos/" + c.Org + "/" + name

	if c.Gitea {
		// Gitea takes the files of an empty repository in one request.
		body := map[string]any{"name": name, "description": about, "private": true, "template": true, "default_branch": "main"}
		if err := c.call("POST", "/orgs/"+c.Org+"/repos", body, nil); err != nil {
			return err
		}
		changes := []map[string]string{}
		for _, f := range all {
			changes = append(changes, map[string]string{"operation": "create", "path": f.path, "content": base64.StdEncoding.EncodeToString(f.data)})
		}
		if err := c.call("POST", base+"/contents", map[string]any{"branch": "main", "message": message, "files": changes}, nil); err != nil {
			return err
		}
		return c.call("PUT", base+"/topics", map[string]any{"topics": []string{model.TemplateTopic}}, nil)
	}

	// GitHub only takes files for a repository that has a commit, so it is
	// started with one and the template is put on top of it. Nothing is
	// forced, so an organization's rules for its main branches are kept.
	var made struct {
		DefaultBranch string `json:"default_branch"`
	}
	body := map[string]any{"name": name, "description": about, "private": true, "is_template": true, "auto_init": true}
	if err := c.call("POST", "/orgs/"+c.Org+"/repos", body, &made); err != nil {
		if e, ok := err.(*Error); ok && e.Status == http.StatusForbidden {
			return fmt.Errorf("%w. Making a repository takes the repository permission Administration, read and write", err)
		}
		return err
	}
	if made.DefaultBranch == "" {
		made.DefaultBranch = "main"
	}
	entries := []map[string]string{}
	for _, f := range all {
		entry := map[string]string{"path": f.path, "mode": "100644", "type": "blob"}
		if utf8.Valid(f.data) {
			entry["content"] = string(f.data)
		} else {
			// A picture or the like cannot be written out as text.
			var blob struct {
				SHA string `json:"sha"`
			}
			if err := c.call("POST", base+"/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(f.data), "encoding": "base64"}, &blob); err != nil {
				return err
			}
			entry["sha"] = blob.SHA
		}
		entries = append(entries, entry)
	}
	var first struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	// GitHub can say the repository is made a moment before its first commit is there.
	for try := 0; ; try++ {
		err := c.call("GET", base+"/git/ref/heads/"+made.DefaultBranch, nil, &first)
		if e, ok := err.(*Error); ok && (e.Status == http.StatusConflict || e.Status == http.StatusNotFound) && try < 10 {
			time.Sleep(time.Second)
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	put := func(entries []map[string]string) error {
		var tree, commit struct {
			SHA string `json:"sha"`
		}
		// Only the template's files: what the first commit held is not kept.
		if err := c.call("POST", base+"/git/trees", map[string]any{"tree": entries}, &tree); err != nil {
			return err
		}
		if err := c.call("POST", base+"/git/commits", map[string]any{"message": message, "tree": tree.SHA, "parents": []string{first.Object.SHA}}, &commit); err != nil {
			return err
		}
		return c.call("PATCH", base+"/git/refs/heads/"+made.DefaultBranch, map[string]any{"sha": commit.SHA}, nil)
	}
	err = put(entries)
	// An app may only write a workflow with the permission Workflows. Without
	// it the template is made without its workflow, and the tests that run on
	// GitHub say what is missing when they cannot be started.
	if e, ok := err.(*Error); ok && strings.Contains(strings.ToLower(e.Message), "workflow") {
		entries = slices.DeleteFunc(entries, func(e map[string]string) bool { return strings.HasPrefix(e["path"], ".github/workflows/") })
		err = put(entries)
	}
	if err != nil {
		return err
	}
	return c.call("PUT", base+"/topics", map[string]any{"names": []string{model.TemplateTopic}}, nil)
}

// Snapshot reads what a repository in the organization looks like right now.
func (c *Client) Snapshot(name string) (model.Snapshot, error) {
	full := c.Org + "/" + name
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
	who := "/collaborators?per_page=100"
	if c.Gitea {
		// Gitea's collaborators are only the people added by hand; this is
		// everyone who can work on the repository, as GitHub's are.
		who = "/assignees"
	}
	if err := c.call("GET", base+who, nil, &collaborators); err != nil {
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
		snap.Commands, snap.Suites = model.MakeTargets(text)
	}

	// What the project is made of shows in the files at the top of it.
	var top []struct {
		Name string `json:"name"`
	}
	if err := c.call("GET", base+"/contents", nil, &top); err != nil && !missing(err) {
		return snap, err
	}
	names := make([]string, len(top))
	for i, f := range top {
		names[i] = f.Name
	}
	snap.Tech = model.TechOf(names)

	// Issues come with pull requests mixed in; an issue with sub-issues is an epic.
	var all []issue
	if err := c.call("GET", base+"/issues?state=all&per_page=100&sort=created&direction=asc", nil, &all); err != nil {
		return snap, err
	}
	// Gitea has no say in the order, and gives the newest first.
	slices.SortFunc(all, func(a, b issue) int { return a.Number - b.Number })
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
		Commit   string  `json:"merge_commit_sha"`
	}
	if err := c.call("GET", base+"/pulls?state=closed&per_page=100&sort=updated&direction=desc", nil, &pulls); err != nil {
		return snap, err
	}
	for _, p := range pulls {
		if p.MergedAt != nil {
			ref := fmt.Sprintf("#%d", p.Number)
			snap.Merged = append(snap.Merged, ref)
			if snap.Commits == nil {
				snap.Commits = map[string]string{}
			}
			snap.Commits[ref] = p.Commit
		} else {
			snap.Closed = append(snap.Closed, fmt.Sprintf("#%d", p.Number))
		}
	}
	return snap, nil
}

// Ahead counts the commits a branch has that the main branch does not, and
// reports whether the branch is in the repository at all.
func (c *Client) Ahead(repo, branch string) (commits int, pushed bool, err error) {
	c.mu.Lock()
	main := c.mainOf[repo]
	c.mu.Unlock()
	if main == "" {
		main = "main"
	}
	// GitHub and Gitea count them under different names.
	var has struct {
		AheadBy int `json:"ahead_by"`
		Total   int `json:"total_commits"`
	}
	err = c.call("GET", "/repos/"+repo+"/compare/"+url.PathEscape(main)+"..."+url.PathEscape(branch), nil, &has)
	if e, ok := err.(*Error); ok && e.Status == http.StatusNotFound {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return max(has.AheadBy, has.Total), true, nil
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

// DeleteBranch removes a branch from a repository. One that is not there
// is removed already.
func (c *Client) DeleteBranch(name, branch string) error {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	at := base + "/git/refs/heads/" + url.PathEscape(branch)
	if c.Gitea {
		at = base + "/branches/" + url.PathEscape(branch)
	}
	if err := c.call("DELETE", at, nil, nil); err != nil && !missing(err) {
		// GitHub says a branch that is not there cannot be processed.
		if e, ok := err.(*Error); !ok || e.Status != http.StatusUnprocessableEntity {
			return err
		}
	}
	return nil
}

// ClosePullRequest closes a pull request without merging it. Its branch stays.
func (c *Client) ClosePullRequest(repo string, number int) error {
	return c.call("PATCH", fmt.Sprintf("/repos/%s/pulls/%d", repo, number), map[string]string{"state": "closed"}, nil)
}

// Merge squashes a pull request into the main branch and removes its branch.
// It returns the commit the pull request became.
func (c *Client) Merge(repo string, number int) (string, error) {
	var pull struct {
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Commit string `json:"merge_commit_sha"`
	}
	at := fmt.Sprintf("/repos/%s/pulls/%d", repo, number)
	if err := c.call("GET", at, nil, &pull); err != nil {
		return "", err
	}
	if c.Gitea {
		if err := c.call("POST", at+"/merge", map[string]string{"Do": "squash"}, nil); err != nil {
			return "", err
		}
		c.call("DELETE", "/repos/"+repo+"/branches/"+url.PathEscape(pull.Head.Ref), nil, nil)
		// Gitea tells the commit on the pull request, once it is merged.
		pull.Commit = ""
		if err := c.call("GET", at, nil, &pull); err != nil {
			return "", err
		}
		return pull.Commit, nil
	}
	var merged struct {
		SHA string `json:"sha"`
	}
	if err := c.call("PUT", at+"/merge", map[string]string{"merge_method": "squash"}, &merged); err != nil {
		return "", err
	}
	// The branch has done its job. Not being able to remove it is no reason to stop.
	c.call("DELETE", "/repos/"+repo+"/git/refs/heads/"+pull.Head.Ref, nil, nil)
	return merged.SHA, nil
}

// head returns the commit a branch is at.
func (c *Client) head(name, branch string) (string, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	if c.Gitea {
		var out struct {
			Commit struct {
				ID string `json:"id"`
			} `json:"commit"`
		}
		err := c.call("GET", base+"/branches/"+url.PathEscape(branch), nil, &out)
		return out.Commit.ID, err
	}
	var out struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := c.call("GET", base+"/git/ref/heads/"+url.PathEscape(branch), nil, &out)
	return out.Object.SHA, err
}

// noBranch says a branch that is not there is not found, in the store's words.
func noBranch(branch string, err error) error {
	if missing(err) {
		return fmt.Errorf("the branch %s is not on GitHub: %w", branch, model.ErrNotFound)
	}
	return err
}

// createBranch makes a branch at a commit.
func (c *Client) createBranch(name, branch, commit string) error {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	if c.Gitea {
		return c.call("POST", base+"/branches", map[string]string{"new_branch_name": branch, "old_ref_name": commit}, nil)
	}
	return c.call("POST", base+"/git/refs", map[string]string{"ref": "refs/heads/" + branch, "sha": commit}, nil)
}

// EnsureBranch makes a branch in a repository from its main branch, or takes
// the one that is there, and returns the commit it is at. The main branch
// itself is refused: changes are merged into it, so it is no place to
// release to.
func (c *Client) EnsureBranch(name, branch string) (string, error) {
	main := c.branch(name)
	if branch == main {
		return "", fmt.Errorf("%s is the branch changes are merged into. Pick another to deploy from: %w", main, model.ErrInvalid)
	}
	at, err := c.head(name, branch)
	if err == nil || !missing(err) {
		return at, err
	}
	if at, err = c.Head(name); err != nil {
		return "", err
	}
	return at, c.createBranch(name, branch, at)
}

// Branches returns the names of a repository's branches, and which of them
// is its main branch.
func (c *Client) Branches(name string) ([]string, string, error) {
	names := []string{}
	base := "/repos/" + c.Org + "/" + url.PathEscape(name) + "/branches"
	for page := 1; ; page++ {
		var list []struct {
			Name string `json:"name"`
		}
		// GitHub reads per_page, Gitea limit.
		if err := c.call("GET", fmt.Sprintf("%s?per_page=100&limit=100&page=%d", base, page), nil, &list); err != nil {
			return nil, "", err
		}
		for _, b := range list {
			names = append(names, b.Name)
		}
		if len(list) < 100 || page >= 20 {
			break
		}
	}
	return names, c.branch(name), nil
}

// MoveBranch moves a branch forward to a commit on the main branch. It
// reports false when the branch has the commit already, and never moves a
// branch backwards or over commits of its own.
func (c *Client) MoveBranch(name, branch, commit string) (bool, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	// How many commits the branch lacks. GitHub and Gitea count them under
	// different names.
	var lacks struct {
		AheadBy int `json:"ahead_by"`
		Total   int `json:"total_commits"`
	}
	err := c.call("GET", base+"/compare/"+url.PathEscape(branch)+"..."+commit, nil, &lacks)
	if missing(err) {
		// Someone removed the branch. It is made again where it should be.
		if _, gone := c.head(name, branch); missing(gone) {
			return true, c.createBranch(name, branch, commit)
		}
	}
	if err != nil {
		return false, err
	}
	if lacks.AheadBy+lacks.Total == 0 {
		return false, nil
	}
	if c.Gitea {
		err = c.call("PUT", base+"/branches/"+url.PathEscape(branch), map[string]any{"new_commit_id": commit, "force": false}, nil)
	} else {
		err = c.call("PATCH", base+"/git/refs/heads/"+url.PathEscape(branch), map[string]any{"sha": commit, "force": false}, nil)
	}
	if err != nil {
		return false, fmt.Errorf("The branch %s could not be moved forward to %.7s. It may hold commits the main branch does not. %w", branch, commit, err)
	}
	return true, nil
}
