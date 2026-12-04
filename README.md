<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.png">
    <img src="docs/logo-light.png" alt="Sprintless" width="340">
  </picture>
</p>

<h3 align="center">Gates over sprints.<br>Human judgment where it matters, over rituals on a calendar.</h3>

<p align="center">
  The pipeline for teams that build with AI. Open source, MIT, one binary on your own server.
</p>

![The Sprintless pipeline: local development, a gate before merge and the environments after it](docs/pipeline.png)

## Why

Agile was built for a world where writing the code was the slow part. A sprint
gave a team two weeks to produce something worth looking at, and the rituals
around it (planning, stand-up, review, retrospective) were where people
steered.

With AI agents the code arrives in minutes. The two weeks are gone, but the
rituals are still on the calendar, and now they are the slow part. People sit
in meetings about work that is already written, while the things that do need
a human wait for the next ceremony.

Sprintless turns it around. Work does not move on a schedule. It moves when
it has passed a **gate**: a short, explicit list of what must be true before
the next step happens. Most of that list is checked by machines. The rest is
a person's judgment, asked for at the exact point where it changes the
outcome, and nowhere else.

## How it works

A **change** is a named piece of work that covers one or more tasks. It keeps
its name from the first commit to production, and it moves through a pipeline
of three kinds of steps:

- **Environments** are where the software lives: local, preview, test, production.
- **Actions** are what happens: open a pull request, merge, deploy.
- **Gates** stand in front of an action and list what must be true first.

A gate can ask for three kinds of things:

| | What | Who answers |
| --- | --- | --- |
| **Test** | A `make test-<name>` target in the project's Makefile | A machine |
| **AI review** | An agent reads the change and reports findings | An AI agent |
| **Approval** | A named person or role says yes | A human |

When everything a gate asks for is met, the change goes through by itself and
stops at the next gate. Nobody merges by hand, nobody picks a version number
and nobody waits for Friday.

You build the pipeline by dragging. Each test, review and approval is a card;
drop it in a gate and on the runner that should do the work (the developer's
machine, your Sprintless server or GitHub). A slow test that blocks every
pull request can be moved to a later gate in one drag.

### From idea to merged

1. **Start a change** from the tasks assigned to you. It becomes a branch on
   your machine.
2. **Work.** The `sprintless` agent on your machine pushes every commit and
   runs the local checks on it.
3. **Open a pull request** when the local checks have passed, as *ready* or
   as a *draft*. A draft stays inside Sprintless and is never merged. It only
   becomes a pull request on GitHub when you mark it ready.
4. **The gate before merge** decides. When it is met, Sprintless merges the
   pull request and GitHub closes the tasks it covers.

## Principles

- **Connector, not owner.** Tasks, code and access stay on GitHub. A project
  is a repository, a member is someone with access to it, a task is an issue
  and an epic is an issue with sub-issues. Sprintless is a layer on top of one
  GitHub organization and can be removed without losing anything.
- **One contract for every project.** A project answers to the same handful
  of `make` commands, so a developer's machine, your server and GitHub all run
  it the same way.
- **Tests are defined in the code, required in the pipeline.** Add a
  `test-<name>` target and Sprintless finds it. Whether a gate requires it,
  and where it runs, is decided in Sprintless.
- **People and agents work the same way.** Same commands, same branches, same
  gates.
- **Small and yours.** One Go binary, a website with no build step, your own
  server. Linux only.

## Status

Sprintless is an early prototype. This is what works and what does not:

| Works today | Not yet |
| --- | --- |
| The visual pipeline editor | Running tests and AI reviews on the server or on GitHub |
| Starting changes from GitHub issues | Preview environments |
| The agent: project folders, branches, local checks, pushing | Deploys, versions and releases (drawn, not done) |
| Draft and ready pull requests, merged when the gate is met | Login (you pick who you are) |
| The terminal UI | A GitHub App (it uses a personal token and polls) |

The plan is in [docs/feature-list.html](docs/feature-list.html).

## Try it

You need Linux, [mise](https://mise.jdx.dev) and `make`.

```bash
git clone https://github.com/OCM-digital/sprintless.git
cd sprintless
make setup
make up
```

Open http://127.0.0.1:7700. You get two made-up projects to play with; nothing
is connected to anything.

### On a developer's machine

With the server running, one line installs the `sprintless` tool, connects it
to the server and starts its agent in the background:

```bash
curl -fsSL http://127.0.0.1:7700/install.sh | sh
```

Then run `sprintless` for local development in the terminal:

| Key | What it does |
| --- | --- |
| `n` | Start a change from your tasks |
| `enter` | Switch to another of your changes |
| `t` | Run the local checks again |
| `p` | Open a pull request, ready or as a draft |
| `r` | Mark a draft ready |
| `tab` | Next project |

The agent keeps one folder per project in `~/sprintless`. For the made-up
projects, which have no repository, the folder starts as an empty git
repository with a Makefile whose tests only print a line.

### On a GitHub organization

Give the server an organization and a token, and its repositories become the
projects:

```bash
GITHUB_TOKEN=$(gh auth token) mise exec -- go run ./cmd/sprintless server -org your-org
```

- The token must be able to read the organization and write to its repositories.
- The pipeline, the changes and their results are kept in `sprintless-<org>.json`.
- Template repositories are not listed as projects.

Use a test organization for now. Sprintless opens and merges real pull requests.

## The project contract

Every Sprintless project has a Makefile with these targets. The
[Next.js template](templates/nextjs) is a working example.

| Command | What it does |
| --- | --- |
| `make setup` | Installs the pinned tools and the dependencies |
| `make up` | Runs the project locally |
| `make test-<name>` | Runs one test suite; there can be any number of them |
| `make package` | Builds what gets deployed |

Tools are pinned per project with [mise](https://mise.jdx.dev), so every
machine runs the same versions. Docker is not required.

## Working on Sprintless

Sprintless follows its own contract:

```bash
make setup      # install the pinned Go version and the dependencies
make up         # run the website on http://127.0.0.1:7700
make test-unit  # run the tests
make package    # build a single binary into dist/
```

Where things are:

- `cmd/sprintless` is the single binary: the server, and the tool on a developer's machine.
- `internal/model` holds the pipeline and the rule for passing a gate.
- `internal/server` serves the API, the website and the install script.
- `internal/github` reads an organization and opens and merges pull requests.
- `internal/agent` keeps a developer's machine and the server in step.
- `internal/tui` is what `sprintless` shows in the terminal.
- `web` is the website in plain HTML, CSS and JavaScript, built into the binary.
- `templates/nextjs` is a starting point for a project: a Next.js website with a backend.

## License

[MIT](LICENSE). Made by [OCM.digital](https://github.com/OCM-digital).
