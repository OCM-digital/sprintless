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
	"slices"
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

// EdgeFunctionPath is where the edge function goes in a site's repository.
const EdgeFunctionPath = "netlify/edge-functions/sprintless-subsites.js"

// The part of the edge function that says how it is put in a repository by
// hand, and what it fetches Netlify's blobs with.
const (
	byHand = `// To make a site ready for subsites:
//   1. npm install @netlify/blobs
//   2. put this file in the repository as
//      netlify/edge-functions/sprintless-subsites.js
//   3. deploy the site
// It is done once. A subsite is added and removed in Sprintless after that,
// without a deploy of this site.`
	bySprintless = `// Sprintless put this file here, and the site is ready for subsites once it
// is deployed with it. A subsite is added and removed in Sprintless after
// that, without a deploy of this site.`
	fromPackage = `from "@netlify/blobs"`
	fromAddress = `from "https://esm.sh/@netlify/blobs"`
)

// StandaloneEdgeFunction is the edge function as Sprintless puts it in a
// repository itself: it fetches what it needs when the site is built, so
// nothing is installed and no other file of the repository changes.
func StandaloneEdgeFunction() []byte {
	out := bytes.Replace(EdgeFunction, []byte(byHand), []byte(bySprintless), 1)
	return bytes.Replace(out, []byte(fromPackage), []byte(fromAddress), 1)
}

// HostFile returns the file a site's repository needs for the site to host
// subsites, and where it goes.
func (c *Client) HostFile() (string, []byte) { return EdgeFunctionPath, StandaloneEdgeFunction() }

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

// Deploy returns what Netlify says about its deploy of a commit to a site:
// the latest one of that commit, among the site's latest deploys.
func (c *Client) Deploy(token, siteID, commit string) (model.HostDeploy, error) {
	var deploys []struct {
		State     string `json:"state"`
		CommitRef string `json:"commit_ref"`
		Problem   string `json:"error_message"`
		AdminURL  string `json:"admin_url"`
		ID        string `json:"id"`
	}
	if err := c.call(token, "GET", "/sites/"+url.PathEscape(siteID)+"/deploys?per_page=40", nil, &deploys); err != nil {
		return model.HostDeploy{}, err
	}
	for _, d := range deploys {
		if d.CommitRef == "" || d.CommitRef != commit {
			continue
		}
		out := model.HostDeploy{Found: true, State: d.State, Problem: d.Problem}
		if d.AdminURL != "" && d.ID != "" {
			out.URL = strings.TrimRight(d.AdminURL, "/") + "/deploys/" + d.ID
		}
		return out, nil
	}
	return model.HostDeploy{}, nil
}

// site is a site the way Netlify tells it.
type site struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	SSLURL      string `json:"ssl_url"`
	AccountID   string `json:"account_id"`
	AccountSlug string `json:"account_slug"`
	Domain      string `json:"custom_domain"`
	Build       struct {
		Provider     string `json:"provider"`
		RepoPath     string `json:"repo_path"`
		RepoBranch   string `json:"repo_branch"`
		Base         string `json:"base"`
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
		Provider: s.Build.Provider, Branch: s.Build.RepoBranch, Base: s.Build.Base,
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

// SetBranch has a site deployed from another branch of its repository: the
// branch whose commits Netlify puts out as the site itself.
func (c *Client) SetBranch(token, siteID, branch string) error {
	var now site
	if err := c.call(token, "PATCH", "/sites/"+url.PathEscape(siteID), map[string]any{"build_settings": map[string]any{"repo_branch": branch}}, &now); err != nil {
		return err
	}
	// The answer is read, so a release is never sent to a branch the site
	// is not deployed from.
	if now.Build.RepoBranch != branch {
		return fmt.Errorf("Netlify did not set %s to be deployed from the branch %s. Set it on Netlify, under Build & deploy in the site's configuration, as the production branch, and add the site here again: %w", now.Name, branch, model.ErrInvalid)
	}
	return nil
}

// SetAccess changes who can see a site. Offline is the site disabled on
// Netlify, which keeps everything it is set up with. Private is what Netlify
// calls a private project, or team login protection on its older plans: a
// visitor logs in on Netlify, and has to be in the account or invited.
func (c *Client) SetAccess(token, siteID, from, to string) error {
	at := "/sites/" + url.PathEscape(siteID)
	if from == model.AccessOffline {
		if err := c.call(token, "PUT", at+"/enable", nil, nil); err != nil {
			return err
		}
	}
	if to == model.AccessOffline {
		return c.call(token, "PUT", at+"/disable?reason="+url.QueryEscape("Taken offline in Sprintless"), nil, nil)
	}
	private := to == model.AccessPrivate
	var now struct {
		Private *bool `json:"sso_login"`
	}
	if err := c.call(token, "PATCH", at, map[string]any{"sso_login": private, "sso_login_context": "all"}, &now); err != nil {
		return err
	}
	// Netlify takes a setting it does not have without a word, so the
	// answer is read: nothing is called private that is not.
	if private && (now.Private == nil || !*now.Private) {
		return fmt.Errorf("Netlify did not make the site private. Its plan may not have private sites; look under Access & security in the site's configuration on Netlify: %w", model.ErrInvalid)
	}
	return nil
}

// zone is a domain whose DNS is on Netlify, the way Netlify tells it.
type zone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	AccountSlug string   `json:"account_slug"`
	Types       []string `json:"supported_record_types"`
}

type record struct {
	Hostname string `json:"hostname"`
	Type     string `json:"type"`
}

// Domains returns the domains whose DNS is on Netlify, each with the names
// under it that are in use already.
func (c *Client) Domains(token string) ([]model.HostDomain, error) {
	var zones []zone
	if err := c.call(token, "GET", "/dns_zones", nil, &zones); err != nil {
		return nil, err
	}
	domains := []model.HostDomain{}
	for _, z := range zones {
		var records []record
		if err := c.call(token, "GET", "/dns_zones/"+url.PathEscape(z.ID)+"/dns_records", nil, &records); err != nil {
			return nil, err
		}
		d := model.HostDomain{ID: z.ID, Name: z.Name, AccountSlug: z.AccountSlug, Taken: []string{}}
		for _, r := range records {
			if !slices.Contains(d.Taken, r.Hostname) {
				d.Taken = append(d.Taken, r.Hostname)
			}
		}
		domains = append(domains, d)
	}
	return domains, nil
}

// CreateSite makes a site of its own on Netlify at an address under a domain
// whose DNS is there: built from a branch of a repository, through the
// connection to GitHub another site in the account has. The address is
// pointed at the site and gets a certificate. A site of that name that is
// built from the same repository already is taken as it is, so it can be
// asked for again.
func (c *Client) CreateSite(token string, domain model.HostDomain, name, address, repo, branch string) (model.HostSite, error) {
	var all []site
	for page := 1; ; page++ {
		var got []site
		if err := c.call(token, "GET", fmt.Sprintf("/sites?filter=all&per_page=100&page=%d", page), nil, &got); err != nil {
			return model.HostSite{}, err
		}
		all = append(all, got...)
		if len(got) < 100 {
			break
		}
	}
	// Netlify builds through its app on GitHub, and only a site that is
	// built that way already knows which installation of it that is: one in
	// the domain's account, built from the same organization on GitHub.
	owner, _, _ := strings.Cut(repo, "/")
	var made site
	installation := 0
	for _, s := range all {
		if s.Name == name {
			if !strings.EqualFold(s.Build.RepoPath, repo) {
				return model.HostSite{}, fmt.Errorf("There is already a site called %s on Netlify, and it is not built from %s: %w", name, repo, model.ErrInvalid)
			}
			made = s
		}
		if s.Domain == address && s.Name != name {
			return model.HostSite{}, fmt.Errorf("%s is the address of the site %s on Netlify already: %w", address, s.Name, model.ErrInvalid)
		}
		from, _, _ := strings.Cut(s.Build.RepoPath, "/")
		if installation == 0 && s.Build.Installation != 0 && s.AccountSlug == domain.AccountSlug && strings.EqualFold(from, owner) {
			installation = s.Build.Installation
		}
	}
	if made.ID == "" {
		if installation == 0 {
			return model.HostSite{}, fmt.Errorf("No site in the account %s on Netlify is built from %s on GitHub yet. Connect one there by hand once, so Netlify has its app on GitHub to build through: %w", domain.AccountSlug, owner, model.ErrInvalid)
		}
		setup := map[string]any{
			"name":          name,
			"custom_domain": address,
			"repo": map[string]any{
				"provider":         "github",
				"repo_path":        repo,
				"repo_branch":      branch,
				"allowed_branches": []string{branch},
				"installation_id":  installation,
			},
		}
		if err := c.call(token, "POST", "/"+url.PathEscape(domain.AccountSlug)+"/sites?configure_dns=true", setup, &made); err != nil {
			return model.HostSite{}, err
		}
	} else if made.Domain != address {
		if err := c.call(token, "PATCH", "/sites/"+url.PathEscape(made.ID), map[string]any{"custom_domain": address}, &made); err != nil {
			return model.HostSite{}, err
		}
	}
	// Netlify points the address at the site itself when it is asked to. If
	// it did not, the address is pointed here.
	records := "/dns_zones/" + url.PathEscape(domain.ID) + "/dns_records"
	var there []record
	if err := c.call(token, "GET", records, nil, &there); err != nil {
		return model.HostSite{}, err
	}
	if !slices.ContainsFunc(there, func(r record) bool { return r.Hostname == address }) {
		var z zone
		c.call(token, "GET", "/dns_zones/"+url.PathEscape(domain.ID), nil, &z)
		kind := "CNAME"
		if slices.Contains(z.Types, "NETLIFY") {
			kind = "NETLIFY"
		}
		point := map[string]any{"type": kind, "hostname": address, "value": made.Name + ".netlify.app"}
		if err := c.call(token, "POST", records, point, nil); err != nil {
			return model.HostSite{}, fmt.Errorf("The site %s is made, but %s could not be pointed at it: %w", made.Name, address, err)
		}
	}
	// The certificate is asked for now. Netlify asks again by itself when
	// the address has not reached every name server yet.
	c.call(token, "POST", "/sites/"+url.PathEscape(made.ID)+"/ssl", nil, nil)
	h := made.host()
	h.URL = "https://" + address
	return h, nil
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
