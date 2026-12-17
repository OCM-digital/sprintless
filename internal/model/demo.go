package model

import "github.com/OCM-digital/sprintless/internal/vault"

// NewDemoStore returns a store filled with made-up projects, so the website
// can be tried before anything real is connected.
// Runner IDs used by the demo projects.
const (
	RunnerGitHub     = "github"
	RunnerSprintless = "sprintless"
	RunnerDeveloper  = "developer"
)

// demoReadmes is what the made-up projects say about themselves.
var demoReadmes = map[string]string{
	"webshop": `# Webshop

The shop at acme.example: catalogue, basket, checkout and the wishlist.

## Getting started

    make setup
    make up

The shop then answers on http://localhost:4780 with a seeded catalogue.

## What is where

| Folder | Holds |
| --- | --- |
| app/ | The pages and the API routes |
| lib/ | Prices, stock and the basket |
| e2e/ | The journeys a customer takes |

## Tests

- **unit** for prices, discounts and stock
- **integration** against a real database
- **e2e** for checkout, from basket to receipt
`,
	"invoices": `# Invoice tool

Turns the hours in the time sheet into invoices, and sends them on the first
of the month.

## Getting started

1. Run make setup
2. Copy the keys for the bank from the test environment
3. Run make up and open http://localhost:8080

## How an invoice is made

Hours are summed per customer and priced from the agreement in force on the
day they were worked. A draft is made first; nothing is sent until someone in
finance has approved the run.

## Commands

    make test-unit
    make test-integration
    make package
`,
}

func NewDemoStore() *Store {
	suite := func(id, runsOn, duration string) Requirement {
		return Requirement{ID: id, Kind: KindSuite, Name: id, RunsOn: runsOn, Duration: duration}
	}
	env := func(id, name, version, url string) Step {
		return Step{ID: id, Kind: StepEnvironment, Name: name, Version: version, URL: url}
	}
	// Opening a pull request and merging happen on GitHub by nature.
	openPR := Step{ID: "do-open-pr", Kind: StepAction, Name: "Submit pull request", RunsOn: RunnerGitHub, Fixed: true, From: "local", Developer: true}
	merge := Step{ID: "do-merge", Kind: StepAction, Name: "Merge", RunsOn: RunnerGitHub, Fixed: true, Builds: true, Merges: true, Detail: "Build, next version"}
	deploy := func(id, name, to string) Step {
		return Step{ID: id, Kind: StepAction, Name: name, RunsOn: RunnerSprintless, To: to, Detail: "Coolify, migrate"}
	}
	// Every open pull request gets its own temporary copy of the app. The
	// Sprintless server hosts it, so the action cannot move to another runner.
	deployPreview := Step{ID: "deploy-preview", Kind: StepAction, Name: "Deploy preview", RunsOn: RunnerSprintless, Fixed: true, To: "preview", Detail: "make up, migrate, seed"}
	preview := func(url string) Step {
		return Step{ID: "preview", Kind: StepEnvironment, Name: "Pull request preview", URL: url, Detail: "Per pull request · Sprintless server"}
	}
	gate := func(id, name string, reqs ...Requirement) Step {
		return Step{ID: id, Kind: StepGate, Name: name, Requirements: reqs}
	}
	// local marks the checks that are part of local development.
	local := func(g Step) Step {
		g.Local = true
		return g
	}
	runners := []Runner{
		{ID: RunnerGitHub, Name: "GitHub", Detail: "Paid per minute"},
		{ID: RunnerSprintless, Name: "Sprintless server", Detail: "Your own runner", Reviews: true},
		{ID: RunnerDeveloper, Name: "Developer's machine", Detail: "The sprintless CLI", Developer: true, Reviews: true},
	}

	webshop := &Project{
		ID: "webshop", Name: "Webshop", Repo: "acme/webshop",
		Members: []string{"Anna", "Jonas", "Mikkel"},
		Runners: runners,
		Steps: []Step{
			env("local", "Local", "", "localhost:4780"),
			local(gate("open-pr", "While developing",
				suite("unit", RunnerDeveloper, "40 s"),
				suite("lint", RunnerDeveloper, "8 s"),
				Requirement{ID: "file-review", Kind: KindReview, Name: "File review", Detail: "qwen-coder, local", RunsOn: RunnerDeveloper},
			)),
			openPR,
			gate("merge", "Before merge",
				suite("integration", RunnerSprintless, "4 min"),
				suite("e2e-smoke", RunnerSprintless, "6 min"),
				Requirement{ID: "pr-review", Kind: KindReview, Name: "Pull request review", Detail: "Claude, external", RunsOn: RunnerSprintless},
			),
			deployPreview,
			preview("pr-214.webshop.example"),
			merge,
			deploy("deploy-test", "Deploy to test", "test"),
			env("test", "Test", "v2.8.0", "test.webshop.example"),
			gate("to-staging", "Before deploy to staging",
				suite("e2e-full", RunnerSprintless, "38 min"),
				suite("migrations", RunnerSprintless, "2 min"),
			),
			deploy("deploy-staging", "Deploy to staging", "staging"),
			env("staging", "Staging", "v2.7.3", "staging.webshop.example"),
			gate("to-prod", "Before deploy to production",
				suite("load", RunnerGitHub, "12 min"),
				Requirement{ID: "release-approval", Kind: KindApproval, Name: "Approval", Role: RoleOwner, RunsOn: RunnerSprintless},
			),
			deploy("deploy-prod", "Deploy to production", "prod"),
			env("prod", "Production", "v2.7.2", "webshop.example"),
		},
		Unassigned: []Requirement{
			suite("visual", "", "9 min"),
			suite("accessibility", "", "3 min"),
			// Added to the Makefile on changes that are not merged yet.
			{ID: "wishlist", Kind: KindSuite, Name: "wishlist", Duration: "20 s", Detail: "Saving, removing and sharing wishlists", AddedBy: "wishlist"},
			{ID: "search", Kind: KindSuite, Name: "search", Duration: "1 min", Detail: "Search results and their order", AddedBy: "pr-215"},
		},
		Items: []Item{
			{ID: "wishlist", Kind: "branch", Title: "Wishlist page", Ref: "wishlist-page", Branch: "wishlist-page", Owner: "Anna", About: "Customers can save products for later.", Unsynced: "2 files changed, 1 commit not pushed", Gate: "open-pr", Results: map[string]Result{
				"unit":        {Status: StatusPassed, Summary: "412 tests passed"},
				"lint":        {Status: StatusPassed},
				"file-review": {Status: StatusPassed, Summary: "No findings in 3 changed files"},
			}},
			{ID: "suggestions", Kind: "branch", Title: "Search suggestions", Ref: "search-suggestions", Branch: "search-suggestions", Owner: "Anna", Gate: "open-pr",
				About: "Suggest products while the customer types.", Results: map[string]Result{
					"unit": {Status: StatusRunning, Summary: "Running"},
				}},
			{ID: "pr-214", Kind: "pr", Title: "Gift card checkout", Ref: "#214", Owner: "Jonas", Gate: "merge", Results: map[string]Result{
				"integration": {Status: StatusPassed, Summary: "88 tests passed"},
				"e2e-smoke": {Status: StatusFailed, Summary: "2 of 31 tests failed",
					Log: "✘ checkout › pays with gift card (12.4s)\n    Expected: \"Order confirmed\"\n    Received: \"Payment declined\"\n    at tests/checkout.spec.ts:48\n\n✘ checkout › gift card balance is shown (3.1s)\n    Timed out waiting for [data-test=balance]\n    at tests/checkout.spec.ts:71"},
				"pr-review": {Status: StatusPassed, Summary: "No blocking findings"},
			}},
			{ID: "pr-215", Kind: "pr", Title: "Faster product search", Ref: "#215", Owner: "Anna", Gate: "merge", Results: map[string]Result{
				"integration": {Status: StatusRunning, Summary: "Running on the Sprintless server, 2 min left"},
			}},
			{ID: "v2.8.0", Kind: "release", Title: "One-page checkout", Ref: "v2.8.0", Owner: "Mikkel", Gate: "to-staging", Results: map[string]Result{
				"e2e-full": {Status: StatusPassed, Summary: "640 tests passed"},
				"migrations": {Status: StatusFailed, Summary: "Migration 0042 fails on a copy of staging data",
					Log: "applying 0042_products_sku_not_null.sql\nERROR: column \"sku\" of relation \"products\" contains null values\n17 rows affected"},
			}},
			{ID: "v2.7.3", Kind: "release", Title: "Order history export", Ref: "v2.7.3", Owner: "Jonas", Gate: "to-prod", Results: map[string]Result{
				"load":             {Status: StatusPassed, Summary: "p95 180 ms at 400 requests/s"},
				"release-approval": {Status: StatusWaiting, Summary: "Waiting for a product owner"},
			}},
		},
	}

	webshop.Epics = []Epic{
		{ID: "checkout", Title: "Checkout", Ref: "#170", Features: []Feature{
			{ID: "f-175", Title: "Export order history", Ref: "#175", Status: "doing", ItemID: "v2.7.3"},
			{ID: "f-180", Title: "Checkout on one page", Ref: "#180", Status: "doing", ItemID: "v2.8.0"},
			{ID: "f-182", Title: "Remember the delivery address", Ref: "#182", Status: "todo", Assignee: "Mikkel"},
			{ID: "f-183", Title: "Check out as a guest", Ref: "#183", Status: "todo", Assignee: "Mikkel"},
		}},
		{ID: "gift-cards", Title: "Gift cards", Ref: "#190", Features: []Feature{
			{ID: "f-198", Title: "Buy a gift card", Ref: "#198", Status: "done"},
			{ID: "f-201", Title: "Pay with a gift card at checkout", Ref: "#201", Status: "doing", ItemID: "pr-214"},
			{ID: "f-202", Title: "Gift card balance page", Ref: "#202", Status: "todo", Assignee: "Anna"},
			{ID: "f-203", Title: "Send a gift card by email", Ref: "#203", Status: "todo", Assignee: "Jonas"},
		}},
		{ID: "search", Title: "Faster search", Ref: "#205", Features: []Feature{
			{ID: "f-207", Title: "Faster product search", Ref: "#207", Status: "doing", ItemID: "pr-215"},
			{ID: "f-208", Title: "Search suggestions", Ref: "#208", Status: "doing", ItemID: "suggestions", Assignee: "Anna"},
		}},
		{ID: "wishlist", Title: "Wishlist", Ref: "#210", Features: []Feature{
			{ID: "f-211", Title: "Wishlist page", Ref: "#211", Status: "doing", ItemID: "wishlist", Assignee: "Anna"},
			{ID: "f-212", Title: "Share a wishlist", Ref: "#212", Status: "todo", Assignee: "Anna"},
			{ID: "f-213", Title: "Remind me about my wishlist", Ref: "#213", Status: "todo", Assignee: "Anna"},
		}},
	}

	// What the shop is there for, and how well its requirements serve it, as
	// Claude would say with a key.
	webshop.Purposes = []Purpose{
		{ID: "u-1", Icon: "compass", Text: "Customers find what they are looking for in the catalogue, quickly."},
		{ID: "u-2", Icon: "heart", Text: "Buying is easy: from the basket to a paid order without detours, also with a gift card."},
		{ID: "u-3", Icon: "anchor", Text: "Customers always know what they have ordered and where it is."},
	}
	webshop.Fits = map[string]Fit{}
	for ref, fit := range map[string]Fit{
		"#175": {Score: 8, Why: "Lets customers see what they have ordered."},
		"#180": {Score: 10, Why: "Takes the detours out of buying."},
		"#182": {Score: 8, Why: "Makes buying again easier."},
		"#183": {Score: 9, Why: "Removes signing up as a detour on the way to a paid order."},
		"#201": {Score: 10, Why: "Paying with a gift card is named in the purpose."},
		"#202": {Score: 7, Why: "Needed for paying with a gift card to work well."},
		"#203": {Score: 5, Why: "Giving a gift card away is beside buying with one."},
		"#207": {Score: 10, Why: "Finding things quickly is the first purpose."},
		"#208": {Score: 8, Why: "Helps customers find what they are looking for."},
		"#211": {Score: 5, Why: "Saving for later could lead to buying, but no purpose asks for it."},
		"#212": {Score: 3, Why: "Sharing lists is a social feature that no purpose asks for."},
		"#213": {Score: 2, Why: "Reminders are marketing, which no purpose asks for."},
	} {
		if f := webshop.featureByRef(ref); f != nil {
			fit.Print = fitPrint(webshop.Purposes, *f)
			webshop.Fits[ref] = fit
		}
	}

	invoices := &Project{
		ID: "invoices", Name: "Invoice tool", Repo: "acme/invoice-tool",
		Members: []string{"Mikkel", "Sara"},
		Runners: runners,
		Steps: []Step{
			env("local", "Local", "", "localhost:8080"),
			local(gate("open-pr", "While developing",
				suite("unit", RunnerDeveloper, "15 s"),
			)),
			openPR,
			gate("merge", "Before merge",
				suite("e2e", RunnerSprintless, "5 min"),
			),
			deployPreview,
			preview("pr-31.invoices.example"),
			merge,
			deploy("deploy-test", "Deploy to test", "test"),
			env("test", "Test", "v0.9.1", "test.invoices.example"),
			gate("to-prod", "Before deploy to production",
				Requirement{ID: "release-approval", Kind: KindApproval, Name: "Approval", Role: RoleDevOps, RunsOn: RunnerSprintless},
			),
			deploy("deploy-prod", "Deploy to production", "prod"),
			env("prod", "Production", "v0.9.0", "invoices.example"),
		},
		Unassigned: []Requirement{
			suite("pdf-snapshots", "", "1 min"),
		},
		Items: []Item{
			{ID: "pr-31", Kind: "pr", Title: "Credit notes", Ref: "#31", Owner: "Sara", Gate: "merge", Results: map[string]Result{
				"e2e": {Status: StatusRunning, Summary: "Running, 3 min left"},
			}},
			{ID: "v0.9.1", Kind: "release", Title: "Reminder emails", Ref: "v0.9.1", Owner: "Sara", Gate: "to-prod", Results: map[string]Result{}},
		},
	}

	invoices.Epics = []Epic{
		{ID: "credit-notes", Title: "Credit notes", Ref: "#25", Features: []Feature{
			{ID: "f-27", Title: "Support credit notes", Ref: "#27", Status: "doing", ItemID: "pr-31"},
			{ID: "f-28", Title: "Credit note as PDF", Ref: "#28", Status: "todo", Assignee: "Sara"},
			{ID: "f-22", Title: "Reminder emails for unpaid invoices", Ref: "#22", Status: "doing", ItemID: "v0.9.1"},
		}},
	}

	webshop.Checkouts = map[string]string{"anna-thinkpad": "wishlist"}

	// Made-up secrets are kept until the server stops.
	secrets, _ := vault.Open("", vault.NewKey())
	return &Store{
		Vault:    secrets,
		Demo:     true,
		projects: []*Project{webshop, invoices},
		people: []Person{
			{Name: "Anna", Machines: []string{"anna-thinkpad", "anna-workstation"}},
			{Name: "Jonas", Machines: []string{"jonas-framework"}},
			{Name: "Mikkel", Machines: []string{"mikkel-laptop", "mikkel-tower"}},
			{Name: "Sara", Machines: []string{"sara-xps"}},
		},
	}
}
