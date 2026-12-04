# sprintless
Quality gates, not sprints - The pipeline for AI-speed development.

## Status

Early prototype. It works from starting a change until its pull request is
merged, on made-up projects or on a GitHub organization. Environments,
versions and deploys are only drawn so far.

## Try it

Sprintless needs [mise](https://mise.jdx.dev) and `make`.

```bash
make setup      # install the pinned Go version
make up         # run the website on http://127.0.0.1:7700
make test-unit  # run the tests
make package    # build a single binary into dist/
```

## On a developer's machine

With the server running, one line installs the `sprintless` tool on a
developer's machine, connects it to the server and starts its agent:

```bash
curl -fsSL http://127.0.0.1:7700/install.sh | sh
```

- `sprintless` shows local development on that machine in the terminal: start
  a change from your tasks, switch between changes, run the checks, open a
  pull request (ready to merge or as a draft) and mark a draft ready.
- `sprintless agent` is what does the work, in the background: it keeps one
  folder per project in `~/sprintless`, switches it to the change you picked,
  runs the local checks after every commit and tells the server how it went.

The demo projects have no repository on GitHub, so their folders start as an
empty git repository with a Makefile whose tests only print a line.

## On a GitHub organization

Without `-org` the server shows made-up projects. With it, the repositories
in a GitHub organization are the projects:

```bash
GITHUB_TOKEN=$(gh auth token) mise exec -- go run ./cmd/sprintless server -org sprintless-app
```

- People with access to a repository are the project's members, issues are its
  tasks (an issue with sub-issues is an epic) and every `test-<name>` target in
  the Makefile is a test.
- A draft stays in Sprintless. A change that is ready becomes a pull request on
  GitHub, and is merged when the gate before merge is met.
- The pipeline, the changes and their results are kept in `sprintless-<org>.json`.
- GitHub is asked every 20 seconds. A GitHub App, which is told instead of
  asking, comes before this runs on a real organization.

## Layout

- `cmd/sprintless` is the single binary: the server, and the tool on a developer's machine.
- `internal/agent` keeps a developer's machine and the server in step.
- `internal/github` reads an organization and opens and merges pull requests.
- `internal/tui` is what `sprintless` shows in the terminal.
- `internal/model` holds the pipeline and the rule for passing a gate.
- `internal/server` serves the API and the website.
- `web` is the website in plain HTML, CSS and JavaScript, built into the binary.
- `templates/nextjs` is a starting point for a project: a Next.js website with a backend.

## Plans

The intended features are listed in [docs/feature-list.html](docs/feature-list.html).
