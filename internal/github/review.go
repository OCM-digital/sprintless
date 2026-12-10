package github

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// What an AI review reads: what a change does, and what was asked for.

// text fetches something GitHub hands out as text and not as JSON.
func (c *Client) text(path, accept string) (string, error) {
	token, err := c.token()
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest("GET", c.API+path, nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("GitHub does not answer: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	if res.StatusCode >= 400 {
		return "", &Error{Status: res.StatusCode, Message: strings.TrimSpace(string(data))}
	}
	return string(data), nil
}

// BranchHead returns the commit a branch is at.
// MainBranch returns the name of a repository's main branch.
func (c *Client) MainBranch(name string) string { return c.branch(name) }

func (c *Client) BranchHead(name, branch string) (string, error) {
	head, err := c.head(name, branch)
	return head, noBranch(branch, err)
}

// BranchDiff returns what a branch changes from the main branch, as a diff.
func (c *Client) BranchDiff(name, branch string) (string, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	compare := base + "/compare/" + url.PathEscape(c.branch(name)) + "..." + url.PathEscape(branch)
	if !c.Gitea {
		return c.text(compare, "application/vnd.github.diff")
	}
	// Gitea tells which commits the branch has, and gives the diff of each.
	var out struct {
		Commits []struct {
			SHA string `json:"sha"`
		} `json:"commits"`
	}
	if err := c.call("GET", compare, nil, &out); err != nil {
		return "", err
	}
	// The newest comes first; a change reads better from its beginning.
	var all strings.Builder
	for _, commit := range slices.Backward(out.Commits) {
		diff, err := c.CommitDiff(name, commit.SHA)
		if err != nil {
			return "", err
		}
		all.WriteString(diff)
	}
	return all.String(), nil
}

// CommitDiff returns what one commit changes, as a diff.
func (c *Client) CommitDiff(name, sha string) (string, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name)
	if c.Gitea {
		return c.text(base+"/git/commits/"+url.PathEscape(sha)+".diff", "text/plain")
	}
	return c.text(base+"/commits/"+url.PathEscape(sha), "application/vnd.github.diff")
}

// IssueText returns what an issue asks for: its title and what is written
// under it.
func (c *Client) IssueText(name string, number int) (title, body string, err error) {
	var out struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	err = c.call("GET", fmt.Sprintf("/repos/%s/%s/issues/%d", c.Org, url.PathEscape(name), number), nil, &out)
	return out.Title, out.Body, err
}
