package model

// NewDemoStore returns a store filled with made-up projects, so the website
// can be tried before anything real is connected.
func NewDemoStore() *Store {
	suite := func(id, name, runsOn, duration string) Requirement {
		return Requirement{ID: id, Kind: KindSuite, Name: name, RunsOn: runsOn, Duration: duration}
	}

	webshop := &Project{
		ID: "webshop", Name: "Webshop", Repo: "acme/webshop",
		Stages: []Stage{
			{ID: "local", Name: "Local", Kind: "local"},
			{ID: "pr", Name: "Pull request", Kind: "pr"},
			{ID: "test", Name: "Test", Kind: "env", Version: "v2.8.0", URL: "test.webshop.example"},
			{ID: "staging", Name: "Staging", Kind: "env", Version: "v2.7.3", URL: "staging.webshop.example"},
			{ID: "prod", Name: "Production", Kind: "env", Version: "v2.7.2", URL: "webshop.example"},
		},
		Gates: []Gate{
			{ID: "open-pr", Name: "Open pull request", From: "local", To: "pr", Requirements: []Requirement{
				suite("unit", "unit", RunsOnLocal, "40 s"),
				suite("lint", "lint", RunsOnLocal, "8 s"),
				{ID: "file-review", Kind: KindReview, Name: "File review", Detail: "qwen-coder, local"},
			}},
			{ID: "merge", Name: "Merge", From: "pr", To: "test", Requirements: []Requirement{
				suite("integration", "integration", RunsOnServer, "4 min"),
				suite("e2e-smoke", "e2e-smoke", RunsOnServer, "6 min"),
				{ID: "pr-review", Kind: KindReview, Name: "Pull request review", Detail: "Claude, external"},
			}},
			{ID: "to-staging", Name: "Promote to staging", From: "test", To: "staging", Requirements: []Requirement{
				suite("e2e-full", "e2e-full", RunsOnServer, "38 min"),
				suite("migrations", "migrations", RunsOnServer, "2 min"),
			}},
			{ID: "to-prod", Name: "Release to production", From: "staging", To: "prod", Requirements: []Requirement{
				suite("load", "load", RunsOnGitHub, "12 min"),
				{ID: "release-approval", Kind: KindApproval, Name: "Approval", Detail: "Release manager"},
			}},
		},
		Unassigned: []Requirement{
			suite("visual", "visual", RunsOnServer, "9 min"),
			suite("accessibility", "accessibility", RunsOnServer, "3 min"),
		},
		Items: []Item{
			{ID: "wishlist", Kind: "branch", Title: "Wishlist page", Ref: "feat/wishlist", Stage: "local", Results: map[string]Result{
				"unit":        {Status: StatusPassed, Summary: "412 tests passed"},
				"lint":        {Status: StatusPassed},
				"file-review": {Status: StatusRunning, Summary: "Reviewing 3 changed files"},
			}},
			{ID: "pr-214", Kind: "pr", Title: "Add gift card checkout", Ref: "#214", Stage: "pr", Results: map[string]Result{
				"integration": {Status: StatusPassed, Summary: "88 tests passed"},
				"e2e-smoke": {Status: StatusFailed, Summary: "2 of 31 tests failed",
					Log: "✘ checkout › pays with gift card (12.4s)\n    Expected: \"Order confirmed\"\n    Received: \"Payment declined\"\n    at tests/checkout.spec.ts:48\n\n✘ checkout › gift card balance is shown (3.1s)\n    Timed out waiting for [data-test=balance]\n    at tests/checkout.spec.ts:71"},
				"pr-review": {Status: StatusPassed, Summary: "No blocking findings"},
			}},
			{ID: "pr-215", Kind: "pr", Title: "Faster product search", Ref: "#215", Stage: "pr", Results: map[string]Result{
				"integration": {Status: StatusRunning, Summary: "Running on server, 2 min left"},
			}},
			{ID: "v2.8.0", Kind: "release", Title: "Release v2.8.0", Ref: "v2.8.0", Stage: "test", Results: map[string]Result{
				"e2e-full": {Status: StatusPassed, Summary: "640 tests passed"},
				"migrations": {Status: StatusFailed, Summary: "Migration 0042 fails on a copy of staging data",
					Log: "applying 0042_products_sku_not_null.sql\nERROR: column \"sku\" of relation \"products\" contains null values\n17 rows affected"},
			}},
			{ID: "v2.7.3", Kind: "release", Title: "Release v2.7.3", Ref: "v2.7.3", Stage: "staging", Results: map[string]Result{
				"load":             {Status: StatusPassed, Summary: "p95 180 ms at 400 requests/s"},
				"release-approval": {Status: StatusWaiting, Summary: "Waiting for Release manager"},
			}},
		},
	}

	invoices := &Project{
		ID: "invoices", Name: "Invoice tool", Repo: "acme/invoice-tool",
		Stages: []Stage{
			{ID: "local", Name: "Local", Kind: "local"},
			{ID: "pr", Name: "Pull request", Kind: "pr"},
			{ID: "test", Name: "Test", Kind: "env", Version: "v0.9.1", URL: "test.invoices.example"},
			{ID: "prod", Name: "Production", Kind: "env", Version: "v0.9.0", URL: "invoices.example"},
		},
		Gates: []Gate{
			{ID: "open-pr", Name: "Open pull request", From: "local", To: "pr", Requirements: []Requirement{
				suite("unit", "unit", RunsOnLocal, "15 s"),
			}},
			{ID: "merge", Name: "Merge", From: "pr", To: "test", Requirements: []Requirement{
				suite("e2e", "e2e", RunsOnServer, "5 min"),
			}},
			{ID: "to-prod", Name: "Release to production", From: "test", To: "prod", Requirements: []Requirement{
				{ID: "release-approval", Kind: KindApproval, Name: "Approval", Detail: "Any maintainer"},
			}},
		},
		Unassigned: []Requirement{
			suite("pdf-snapshots", "pdf-snapshots", RunsOnLocal, "1 min"),
		},
		Items: []Item{
			{ID: "pr-31", Kind: "pr", Title: "Support credit notes", Ref: "#31", Stage: "pr", Results: map[string]Result{
				"e2e": {Status: StatusPassed, Summary: "54 tests passed"},
			}},
			{ID: "v0.9.1", Kind: "release", Title: "Release v0.9.1", Ref: "v0.9.1", Stage: "test", Results: map[string]Result{}},
		},
	}

	return &Store{projects: []*Project{webshop, invoices}}
}
