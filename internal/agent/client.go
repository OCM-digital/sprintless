package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Client talks to the Sprintless server's API.
type Client struct {
	Server string
	Token  string // says who this machine belongs to, on a server people sign in to
	HTTP   *http.Client
}

// NewClient returns a client for the server at the given address. The token
// is the one the website hands out for a machine; a server nobody signs in to
// needs none.
func NewClient(server, token string) *Client {
	return &Client{Server: strings.TrimRight(server, "/"), Token: token, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func (c *Client) do(method, path string, body, out any) error {
	var payload bytes.Buffer
	if body != nil {
		json.NewEncoder(&payload).Encode(body)
	}
	req, err := http.NewRequest(method, c.Server+path, &payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the Sprintless server at %s does not answer", c.Server)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var failure struct {
			Error string `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&failure)
		if failure.Error == "" {
			failure.Error = "the server answered " + res.Status
		}
		return errors.New(failure.Error)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c *Client) change(project, path string, body any) (model.ProjectView, error) {
	var v model.ProjectView
	return v, c.do("POST", "/api/projects/"+url.PathEscape(project)+path, body, &v)
}

// Projects returns every project on the server.
func (c *Client) Projects() ([]model.ProjectView, error) {
	var v []model.ProjectView
	return v, c.do("GET", "/api/projects", nil, &v)
}

// People returns everyone who uses the server, with their machines.
func (c *Client) People() ([]model.Person, error) {
	var v []model.Person
	return v, c.do("GET", "/api/people", nil, &v)
}

// Me returns whether people sign in on the server, and who the token says
// this machine belongs to.
func (c *Client) Me() (login bool, name string, err error) {
	var v struct {
		Login bool   `json:"login"`
		Name  string `json:"name"`
	}
	return v.Login, v.Name, c.do("GET", "/api/me", nil, &v)
}

// Info reports whether the server's projects are made up and, when they are
// not, what to put before owner/name.git to fetch one.
func (c *Client) Info() (demo bool, git string, err error) {
	var v struct {
		Demo bool   `json:"demo"`
		Git  string `json:"git"`
	}
	err = c.do("GET", "/api/info", nil, &v)
	if v.Git == "" {
		v.Git = "git@github.com:"
	}
	return v.Demo, v.Git, err
}

// AddMachine tells the server that the machine is one of the person's.
func (c *Client) AddMachine(person, machine string) error {
	var v []model.Person
	return c.do("POST", "/api/people/"+url.PathEscape(person)+"/machines", map[string]string{"machine": machine}, &v)
}

// Start begins a change.
func (c *Client) Start(project string, ch model.Change) (model.ProjectView, error) {
	return c.change(project, "/changes", ch)
}

// Checkout says which change a machine is working on.
func (c *Client) Checkout(project, machine, item string) (model.ProjectView, error) {
	return c.change(project, "/checkouts", map[string]string{"machine": machine, "itemId": item})
}

// OpenPullRequest opens a pull request for a change, as a draft or ready to merge.
func (c *Client) OpenPullRequest(project, item string, draft bool) (model.ProjectView, error) {
	return c.change(project, "/items/"+url.PathEscape(item)+"/pull-request", map[string]bool{"draft": draft})
}

// Ready marks a draft pull request as ready to merge.
func (c *Client) Ready(project, item string) (model.ProjectView, error) {
	return c.change(project, "/items/"+url.PathEscape(item)+"/ready", struct{}{})
}

// Report tells how one check went for a change, with what it printed.
func (c *Client) Report(project, item, requirement, status, summary, log string) (model.ProjectView, error) {
	return c.ReportRun(project, item, requirement, model.Result{Status: status, Summary: summary, Log: log})
}

// ReportRun tells how one check went, and on which commit and machine it ran.
func (c *Client) ReportRun(project, item, requirement string, res model.Result) (model.ProjectView, error) {
	return c.change(project, "/items/"+url.PathEscape(item)+"/results", map[string]string{
		"requirementId": requirement, "status": res.Status, "summary": res.Summary, "log": res.Log,
		"commit": res.Commit, "machine": res.Machine,
	})
}

// Sync tells what the machine has that the branch on GitHub does not.
func (c *Client) Sync(project, item, unsynced string) (model.ProjectView, error) {
	return c.change(project, "/items/"+url.PathEscape(item)+"/sync", map[string]string{"unsynced": unsynced})
}
