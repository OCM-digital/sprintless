// Package netlify talks to Netlify: it lists the sites a token can see, makes
// the site a subsite is deployed to, and tells a host site which paths it
// hands to subsites.
package netlify

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/OCM-digital/sprintless/internal/model"
)

// EdgeFunction is what a site needs to host subsites: an edge function that
// reads which paths belong to which subsite and fetches them from there. It
// goes in the site's repository as netlify/edge-functions/sprintless-subsites.js.
//
//go:embed sprintless-subsites.js
var EdgeFunction []byte

// Where the edge function answers that it is there, and what it keeps the
// paths in. The edge function names the same three.
const (
	readyPath = "/.sprintless/subsites"
	blobStore = "site:sprintless" // a store that belongs to the site, not to one deploy
	blobKey   = "subsites"
)

// Client is Netlify's API. The zero value is ready to use.
type Client struct {
	API  string       // where the API is; Netlify's own when empty
	HTTP *http.Client // what requests are sent with; one with a time limit when nil
}

var _ model.Hosting = (*Client)(nil)

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// seen is a client for looking at a site as a visitor would: it gives up
// quickly and does not follow where a page sends it on to.
func (c *Client) seen() *http.Client {
	seen := *c.http()
	seen.Timeout = 6 * time.Second
	seen.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &seen
}

// call sends a request to the API and reads the answer into out, when there
// is one to read it into.
func (c *Client) call(token, method, path string, in, out any) error {
	api := c.API
	if api == "" {
		api = "https://api.netlify.com/api/v1"
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, api+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("Netlify could not be reached: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("Netlify does not accept the token: %w", model.ErrInvalid)
	case res.StatusCode >= 300:
		var said struct {
			Message string         `json:"message"`
			Errors  map[string]any `json:"errors"`
		}
		json.Unmarshal(data, &said)
		what := said.Message
		if what == "" && len(said.Errors) > 0 {
			what = fmt.Sprint(said.Errors)
		}
		if what == "" {
			what = res.Status
		}
		return fmt.Errorf("Netlify said no to %s %s: %s", method, path, what)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// site is a site the way Netlify tells it.
type site struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	SSLURL      string `json:"ssl_url"`
	AccountID   string `json:"account_id"`
	AccountSlug string `json:"account_slug"`
	Build       struct {
		Provider     string `json:"provider"`
		RepoPath     string `json:"repo_path"`
		Installation int    `json:"installation_id"`
	} `json:"build_settings"`
}

func (s site) host() model.HostSite {
	address := s.SSLURL
	if address == "" {
		address = s.URL
	}
	return model.HostSite{
		ID: s.ID, Name: s.Name, URL: strings.TrimRight(address, "/"),
		Account: s.AccountID, AccountSlug: s.AccountSlug,
		Repo: s.Build.RepoPath, Installation: s.Build.Installation,
	}
}

// Sites returns every site the token can see, each with whether it is ready
// to host subsites.
func (c *Client) Sites(token string) ([]model.HostSite, error) {
	sites := []model.HostSite{}
	for page := 1; ; page++ {
		var got []site
		if err := c.call(token, "GET", fmt.Sprintf("/sites?filter=all&per_page=100&page=%d", page), nil, &got); err != nil {
			return nil, err
		}
		for _, s := range got {
			sites = append(sites, s.host())
		}
		if len(got) < 100 {
			break
		}
	}
	// Each site is asked itself, a handful at a time.
	var wg sync.WaitGroup
	room := make(chan struct{}, 8)
	for i := range sites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			room <- struct{}{}
			sites[i].Ready = c.ready(sites[i].URL)
			<-room
		}()
	}
	wg.Wait()
	return sites, nil
}

// Site returns one site, with whether it is ready to host subsites.
func (c *Client) Site(token, id string) (model.HostSite, error) {
	var got site
	if err := c.call(token, "GET", "/sites/"+url.PathEscape(id), nil, &got); err != nil {
		return model.HostSite{}, err
	}
	h := got.host()
	h.Ready = c.ready(h.URL)
	return h, nil
}

// ready asks a site whether it runs the edge function.
func (c *Client) ready(address string) bool {
	if address == "" {
		return false
	}
	res, err := c.seen().Get(address + readyPath)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var said struct {
		Sprintless string `json:"sprintless"`
	}
	return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 1<<10)).Decode(&said) == nil && said.Sprintless == "subsites"
}

// Answers reports whether there is something at an address already: anything
// but a page that is not found.
func (c *Client) Answers(address string) (bool, error) {
	res, err := c.seen().Get(address)
	if err != nil {
		return false, fmt.Errorf("%s could not be reached: %w", address, err)
	}
	res.Body.Close()
	return res.StatusCode != http.StatusNotFound, nil
}

// CreateSubsite makes the site a subsite is deployed to, in the account of
// the site that hosts it: built from a branch of a repository, through the
// connection to GitHub the host site has, and told the path it is served
// under as BASE_PATH. A site of that name that is built from the same
// repository already is taken as it is, so it can be asked for again.
func (c *Client) CreateSubsite(token string, host model.HostSite, name, repo, branch, path string) (model.HostSite, error) {
	var named []site
	if err := c.call(token, "GET", "/sites?filter=all&name="+url.QueryEscape(name), nil, &named); err != nil {
		return model.HostSite{}, err
	}
	var made site
	for _, s := range named {
		if s.Name != name {
			continue
		}
		if !strings.EqualFold(s.Build.RepoPath, repo) {
			return model.HostSite{}, fmt.Errorf("There is already a site called %s on Netlify, and it is not built from %s: %w", name, repo, model.ErrInvalid)
		}
		made = s
	}
	if made.ID == "" {
		setup := map[string]any{
			"name": name,
			"repo": map[string]any{
				"provider":         "github",
				"repo_path":        repo,
				"repo_branch":      branch,
				"allowed_branches": []string{branch},
				"installation_id":  host.Installation,
			},
		}
		if err := c.call(token, "POST", "/"+url.PathEscape(host.AccountSlug)+"/sites", setup, &made); err != nil {
			return model.HostSite{}, err
		}
	}
	// The path is set anew each time, so asking again with another one works.
	env := "/accounts/" + url.PathEscape(made.AccountID) + "/env"
	c.call(token, "DELETE", env+"/BASE_PATH?site_id="+url.QueryEscape(made.ID), nil, nil)
	vars := []map[string]any{{"key": "BASE_PATH", "values": []map[string]string{{"value": path, "context": "all"}}}}
	if err := c.call(token, "POST", env+"?site_id="+url.QueryEscape(made.ID), vars, nil); err != nil {
		return model.HostSite{}, err
	}
	// Built now, so that it is built knowing its path.
	if err := c.call(token, "POST", "/sites/"+url.PathEscape(made.ID)+"/builds", map[string]any{}, nil); err != nil {
		return model.HostSite{}, err
	}
	return made.host(), nil
}

// SetRoutes tells a host site which paths it hands to which subsite: each
// path with the address the subsite is at. It replaces what was there. The
// site's edge function reads it from the site's blobs, and has the new paths
// within a minute.
func (c *Client) SetRoutes(token, siteID string, routes map[string]string) error {
	// Netlify does not take the blob itself: it answers with an address to
	// send it to, which is good for a short while.
	api := c.API
	if api == "" {
		api = "https://api.netlify.com/api/v1"
	}
	at := api + "/blobs/" + url.PathEscape(siteID) + "/" + blobStore + "/" + blobKey
	req, err := http.NewRequest("PUT", at, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json;type=signed-url")
	res, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("Netlify could not be reached: %w", err)
	}
	var signed struct {
		URL string `json:"url"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&signed)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || err != nil || signed.URL == "" {
		return fmt.Errorf("Netlify would not take the paths of the subsites: %s", res.Status)
	}
	if routes == nil {
		routes = map[string]string{}
	}
	data, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	if req, err = http.NewRequest("PUT", signed.URL, bytes.NewReader(data)); err != nil {
		return err
	}
	req.Header.Set("Cache-Control", "max-age=0, stale-while-revalidate=60")
	if res, err = c.http().Do(req); err != nil {
		return fmt.Errorf("Netlify could not be reached: %w", err)
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("Netlify would not take the paths of the subsites: %s", res.Status)
	}
	return nil
}
