package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/OCM-digital/sprintless/internal/link"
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
	return &Client{Server: strings.TrimRight(server, "/"), Token: token, HTTP: &http.Client{Timeout: 15 * time.Second, Transport: transport()}}
}

// transport is how the server is reached. A development environment the
// server itself keeps reaches it through a socket the server shares with it,
// named in SPRINTLESS_SOCKET, whatever the address says.
func transport() http.RoundTripper {
	socket := os.Getenv("SPRINTLESS_SOCKET")
	if socket == "" {
		return http.DefaultTransport
	}
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
}

// DialLink opens the line the server asks this machine things over, saying
// what the machine can do.
func (c *Client) DialLink(ctx context.Context, hello link.Hello) (*websocket.Conn, error) {
	about, _ := json.Marshal(hello)
	header := http.Header{}
	header.Set("User-Agent", fmt.Sprintf("sprintless/%d (%s)", Protocol, Platform()))
	if c.Token != "" {
		header.Set("Authorization", "Bearer "+c.Token)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, c.Server+"/api/link?hello="+url.QueryEscape(string(about)), &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: transport()}, HTTPHeader: header,
	})
	return ws, err
}

// Protocol is how the tool talks to the server. It goes up when the tool
// changes in a way an older one cannot keep up with, and the server then
// tells an older one, which updates itself. A tool from before it said
// which it is, is too old as well.
const Protocol = 1

// ErrTooOld is the server saying this sprintless is too old to work with it.
var ErrTooOld = errors.New("this sprintless is older than the server")

// sign says to the server which sprintless asks.
func (c *Client) sign(req *http.Request) {
	req.Header.Set("User-Agent", fmt.Sprintf("sprintless/%d (%s)", Protocol, Platform()))
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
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
	c.sign(req)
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
		if res.StatusCode == http.StatusUpgradeRequired {
			return fmt.Errorf("%w: %s", ErrTooOld, failure.Error)
		}
		return errors.New(failure.Error)
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Env returns the secrets of an environment as a .env file. allowed is false
// when whoever this machine belongs to may not see them.
func (c *Client) Env(project, env string) (text string, allowed bool, err error) {
	req, err := http.NewRequest("GET", c.Server+"/api/projects/"+url.PathEscape(project)+"/environments/"+url.PathEscape(env)+"/env?for=machine", nil)
	if err != nil {
		return "", false, err
	}
	c.sign(req)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("the Sprintless server at %s does not answer", c.Server)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	switch {
	case err != nil:
		return "", false, err
	case res.StatusCode == http.StatusForbidden:
		return "", false, nil
	case res.StatusCode >= 400:
		return "", false, errors.New("the server answered " + res.Status)
	}
	return string(data), true, nil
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

// ChangeTerm returns what a request for change is called, as an
// administrator has named it on the server.
func (c *Client) ChangeTerm() (string, error) {
	var v struct {
		ChangeTerm string `json:"changeTerm"`
	}
	err := c.do("GET", "/api/me", nil, &v)
	return v.ChangeTerm, err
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
	// A development environment on the server is told by the server that
	// keeps it where repositories are fetched from there, and so is an
	// expansion machine: neither has keys of its own.
	if from := os.Getenv("SPRINTLESS_GIT_FROM"); from != "" && (Managed() || Expansion() != "") {
		v.Git = from
	}
	return v.Demo, v.Git, err
}

// GitCredential returns what lets git in to a project's repository over
// HTTPS, for a development environment the server keeps.
func (c *Client) GitCredential(project string) (username, password string, err error) {
	var v struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	err = c.do("GET", "/api/projects/"+url.PathEscape(project)+"/git-credential", nil, &v)
	return v.Username, v.Password, err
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

// DevServer tells whether a project's local server runs on the machine, and
// why it stopped when it stopped by itself.
func (c *Client) DevServer(project, machine, person string, running bool, problem, log string, port int, holder string) (model.ProjectView, error) {
	return c.change(project, "/dev-servers/"+url.PathEscape(machine)+"/state", map[string]any{
		"person": person, "running": running, "problem": problem, "log": log, "port": port, "holder": holder,
	})
}

// Sync tells what the machine has that the branch on GitHub does not.
func (c *Client) Sync(project, item, unsynced string) (model.ProjectView, error) {
	return c.change(project, "/items/"+url.PathEscape(item)+"/sync", map[string]string{"unsynced": unsynced})
}
