package github

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/OCM-digital/sprintless/internal/model"
)

// Workflow is the GitHub Actions workflow a project runs its tests on GitHub
// with. Sprintless starts it with the test to run and a key it finds the run
// by again; the template that comes with Sprintless has it.
const Workflow = "sprintless.yml"

// DispatchTest starts the workflow on a branch, to run `make test-<test>`.
// The run is called after the key, so it can be found with TestRun.
func (c *Client) DispatchTest(name, branch, test, key string) error {
	if c.Gitea {
		return fmt.Errorf("tests on GitHub run as GitHub Actions, and the Gitea that stands in for GitHub here does not run them: %w", model.ErrNoWorkflow)
	}
	at := "/repos/" + c.Org + "/" + url.PathEscape(name) + "/actions/workflows/" + Workflow + "/dispatches"
	err := c.call("POST", at, map[string]any{"ref": branch, "inputs": map[string]string{"test": test, "key": key}}, nil)
	if e, ok := err.(*Error); ok {
		switch {
		case e.Status == http.StatusNotFound:
			return fmt.Errorf("the repository has no .github/workflows/%s on the branch %s: %w", Workflow, branch, model.ErrNoWorkflow)
		case e.Status == http.StatusForbidden:
			return fmt.Errorf("%w. Starting a workflow takes the GitHub App's repository permission Actions, read and write", err)
		case e.Status == http.StatusUnprocessableEntity:
			return fmt.Errorf("GitHub will not start .github/workflows/%s (%s). It must have a workflow_dispatch trigger that takes the inputs test and key: %w", Workflow, e.Message, model.ErrNoWorkflow)
		}
	}
	return err
}

// TestRun finds the run that was started with the key, and reports false
// when GitHub does not list it (yet).
func (c *Client) TestRun(name, branch, key string) (model.WorkflowRun, bool, error) {
	if c.Gitea {
		return model.WorkflowRun{}, false, nil
	}
	var out struct {
		Runs []struct {
			ID         int64  `json:"id"`
			Title      string `json:"display_title"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			URL        string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	q := url.Values{"branch": {branch}, "event": {"workflow_dispatch"}, "per_page": {"50"}}
	at := "/repos/" + c.Org + "/" + url.PathEscape(name) + "/actions/workflows/" + Workflow + "/runs?" + q.Encode()
	if err := c.call("GET", at, nil, &out); err != nil {
		if missing(err) {
			return model.WorkflowRun{}, false, nil
		}
		return model.WorkflowRun{}, false, err
	}
	for _, r := range out.Runs {
		if strings.Contains(r.Title, key) {
			return model.WorkflowRun{ID: r.ID, Done: r.Status == "completed", Passed: r.Conclusion == "success", Conclusion: r.Conclusion, URL: r.URL}, true, nil
		}
	}
	return model.WorkflowRun{}, false, nil
}

// A line of a log from GitHub Actions starts with when it was written.
var stamp = regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\dT[\d:.]+Z `)

// RunLog returns what the jobs of a run printed, one after the other.
func (c *Client) RunLog(name string, id int64) (string, error) {
	base := "/repos/" + c.Org + "/" + url.PathEscape(name) + "/actions"
	var out struct {
		Jobs []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"jobs"`
	}
	if err := c.call("GET", fmt.Sprintf("%s/runs/%d/jobs", base, id), nil, &out); err != nil {
		return "", err
	}
	var all []string
	for _, j := range out.Jobs {
		text, err := c.text(fmt.Sprintf("%s/jobs/%d/logs", base, j.ID), "application/vnd.github+json")
		if err != nil {
			return "", err
		}
		all = append(all, stamp.ReplaceAllString(strings.TrimSpace(text), ""))
	}
	return strings.Join(all, "\n\n"), nil
}
