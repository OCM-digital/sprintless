<p align="center">
  <img src="web/intro.jpg" alt="Sprintless. Gates over sprints. Human judgment where it matters, over rituals on a calendar." width="100%">
</p>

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
  is a repository an administrator has added, a member is someone with access
  to it, a task is an issue and an epic is an issue with sub-issues. Sprintless is a layer on top of one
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
  server. The server runs on Linux; the tool on developers' machines runs on
  Linux and macOS.

## Status

Sprintless is an early prototype. This is what works and what does not:

| Works today | Not yet |
| --- | --- |
| The visual pipeline editor | AI reviews on GitHub |
| Starting changes from GitHub issues | A database of its own for a preview |
| The agent: project folders, branches, local checks, pushing, while `sprintless` is open, on Linux and macOS | Deploys to a server, versions and releases (drawn, not done) |
| Draft and ready pull requests, merged when the gate is met | Events from GitHub (it asks every 20 seconds) |
| The terminal UI | Setting the GitHub App up from the website |
| Signing in with GitHub through the server's own GitHub App | Making a project ready for Sprintless with one click |
| Adding a repository as a project, or a new one from a template; a template comes built in | Roles carried over to GitHub |
| Roles handed out by an administrator | AI reviews other than the one below |
| Environments deployed from a branch (Netlify, Vercel), released when their gate is met | Other kinds of environment |
| Netlify subsites: a project served under a path of another site, set up from Sprintless | |
| Approvals asked of a role or of one person, listed as your tasks on the front page | |
| A test webshop per project, behind More tests on the pipeline page: what the project is made of, read from the files in its repository, and only the tests that come with Sprintless for that, added with a click | Tests that drive the running site in a browser |
| Secrets per environment in a vault on the server, encrypted, with the project's creator deciding who may see and change them; written to `.env` on developers' machines for local development, and copied to GitHub's environment secrets when asked | Secrets pushed to Netlify and other hosts |
| The AI review "Check changes against requirements": Claude holds a change's diff up against the issues it covers, on the Sprintless server | |
| Sprintless Coder: a code editor in the project, on your dev environment and the change you work on, with a live preview and Claude | Terminals and debugging in the Coder |
| Development environments on the Sprintless server, a container per developer | Limits on how many development environments a server keeps |
| Expansion machines: a virtual machine at Hetzner for one developer and one project, made and removed on the administration page | Tried against Hetzner itself; machines that are stopped when nobody uses them; tests and previews run on one |
| `make seed`: test data that goes in whenever a project is set up | |
| Previews: a change that is submitted runs on the Sprintless server, in a container of its own, for whoever approves it. It follows the change's commits, sleeps when nobody looks and is removed at the merge | Previews of what `make package` builds; a preview runs `make up` |
| A release log per environment: what went out when, whose it was and who approved it | |
| A release to a site on Netlify is followed until Netlify says it is out | Knowing when other hosts have put a release out |
| Submitting a change commits what is not committed yet on the machine it is on, and submits when the tests have passed on it | |
| New with Claude: a requirement is taken in through a dialogue with Claude, who knows the project's purpose, its README and `docs/`, and its backlog. It says when something is there already or beside the purpose, and ends in a ticket you read, change and add | Answers that arrive word by word |
| The widget: the same dialogue in a frame on another website, such as a customer portal, for that website's own users. The website's server holds the project's key and asks for a session per person; an administrator turns it on per project, which makes its key, and names the websites. Or one website gets the portal's key under Administration and works with every project by its repository, with no key per project | Pictures and files in a dialogue |

The plan is in [docs/feature-list.html](docs/feature-list.html).

## Try it

You need Linux, [mise](https://mise.jdx.dev) and `make`.

```bash
git clone https://github.com/OCM-digital/sprintless.git
cd sprintless
make setup
make demo
```

Open http://127.0.0.1:7700. You get made-up projects to play with as Anna, one
of the made-up people; nothing is connected to anything.

### On a developer's machine

With the server running, one line installs the `sprintless` tool, on Linux or
a Mac, and connects it to the server:

```bash
curl -fsSL http://127.0.0.1:7700/install.sh | sh
```

On a server people sign in to, copy the line from "Get sprintless on your
machine" on the website. It carries a token that says the machine is yours.

The tool does its work while it is open: `sprintless`, or `sprintless agent`
without the window. Nothing runs in the background. When the server has a
newer tool, `sprintless` updates itself. When it starts, it does so before
anything else. While it is open, it asks every five minutes; when there is a
newer one it stops its work and says so. OK starts it again on the new one,
and so do ten seconds without an answer, for a machine nobody sits at. The same happens when the server finds a tool too old to work with.
`sprintless update` updates it at once.

`make package` builds the server with the tool inside it for Linux and macOS,
on x86_64 and arm64, and the server hands out the one for each machine. On a
Mac it is not signed by a developer and does not need to be: it is
downloaded with `curl`, not a browser, so macOS runs it as it is. Downloaded
in a browser instead, macOS would refuse it.

Then run `sprintless` for local development in the terminal. Everything on
it can be clicked, and has a key as well:

| Key | What it does |
| --- | --- |
| `n` | Start a change from your tasks |
| `enter` | Switch to another of your changes |
| `t` | Run the local checks again |
| `p` | Open a pull request, ready or as a draft |
| `r` | Mark a draft ready |
| `f` | Pick the folder the project is kept in |
| `tab` | Next project |

You say where projects are checked out. `sprintless connect` asks for the
folder they go in, `~/sprintless` unless you say otherwise, and each project
gets a folder of its own there. `f` picks another folder for one project: a
project that is fetched already is moved, and a folder where you fetched it
yourself is used as it is. For the made-up
projects, which have no repository, the folder starts as an empty git
repository with a Makefile whose tests only print a line.

### On a GitHub organization

Every Sprintless server has its own GitHub App, owned by the organization it
serves. People sign in through it and the server acts on the repositories as
it. Create one under the organization's settings, Developer settings, GitHub
Apps:

- **Callback URL:** the server's address followed by `/auth/github/callback`,
  such as `http://127.0.0.1:7700/auth/github/callback`.
- **Webhook:** not active.
- **Repository permissions:** Actions, Administration, Contents, Issues,
  Pull requests and Workflows with read and write. Actions starts the tests
  that run on GitHub; Workflows lets the template that comes with Sprintless
  carry the workflow they run with.
- **Organization permissions:** Members with read. For a requirement to be
  given a type and a priority, also Issue types and Issue fields with read;
  without them those two are not asked for.
- **Where it can be installed:** only on this account.

Generate a client secret and a private key for it, install it on the
organization for all repositories, and put this in a `.env` file where the
server is started:

```bash
SPRINTLESS_GITHUB_APP_ID=123456
SPRINTLESS_GITHUB_CLIENT_ID=Iv23...
SPRINTLESS_GITHUB_CLIENT_SECRET=...
SPRINTLESS_GITHUB_PRIVATE_KEY=~/.config/sprintless/github-app.pem
SPRINTLESS_URL=http://127.0.0.1:7700
```

`SPRINTLESS_URL` is the address people reach the server at; without it the
server assumes the address it listens on. Then run it on the organization:

```bash
mise exec -- go run ./cmd/sprintless server -org your-org
```

- Only members of the organization can sign in. The first one to do so
  becomes the administrator.
- No repository is a project until an administrator adds it: one the
  organization already has, or a new one made from a template repository.
- A template repository is made for Sprintless when it carries the topic
  `sprintless-template` on GitHub: a project started from it has the make
  commands and can be worked on right away. Give the topic to your own
  templates when they have them. Other templates can be started from too, but
  the project then waits for its commands.
- A template is shown by the first heading of its README, with the README
  beside it, so write there what the template is.
- A project Sprintless started from a template says so next to its name when
  the template has changed since. From there a change is started that brings
  over the files the project has not touched itself; it goes through the
  pipeline like any other change. Files the project changed too are left
  alone and named.
- Click a test to see its latest runs, passed or failed, and open one to read
  what it printed. The 30 latest runs of each test are kept, for the tests
  that run on a developer's machine. Runs on GitHub are not read yet.
- When the server starts, it puts the templates it carries in the
  organization, as the private repositories `sprintless-nextjs-template` (a
  Next.js website with a backend), `sprintless-static-template` (a static
  website with no backend) and `sprintless-stack-template` (an app with an
  API, a worker, an admin and a database in a container), each where there
  is no repository of that name.
  They are yours from then on: change them, or remove the topic from one to
  put it aside. Deleting one only has it made anew.
- On the pipeline page, under the tests that are in no gate, are the
  suggested tests for the project: the ones that come with Sprintless for
  what it is made of, and the ones for any project, that it does not have
  yet. One is dragged up among the project's tests, or straight to a gate.
  A dialog then says what the test runs, what has to be in place for it to
  pass and where it goes, and adding it is one click from there.
- A project's purpose is written on its requirements page: what it is
  there for, in words, each with an icon. It is kept in Sprintless. With an
  Anthropic key, Claude holds every open requirement against it and gives
  it a number from 1 to 10, shown as a bar: 10 is squarely within the
  purpose, 1 is scope creep. It is given again when the requirement or the
  purpose changes.
- A requirement is a bug or a feature. Where the organization has issue
  types on GitHub, those are used; where it has none, the type is kept as
  a label on the issue.
- Submitting a change that is not clean asks first: the work on the machine
  that GitHub does not have is committed and pushed along with it. With an
  Anthropic key, Claude writes the commit message from what has changed.
- Every project has a settings page, behind the gear beside its views: its
  repository, who added it, what it was started from, its environments and
  what its pipeline holds.
- There, an administrator can take a project out of Sprintless, after
  being asked. **Remove from Sprintless** does only that: the repository,
  its Makefile and its workflows are left exactly as they are, and the
  project can be added again, with a new pipeline. The tests, reviews,
  approvals and releases of its pipeline no longer run. **Archive** archives
  the repository on GitHub first, and **Delete** deletes it there, which
  cannot be undone and takes typing the project's name. What only Sprintless
  held goes in all three: the pipeline, the changes in it, the release log
  and the secrets of its environments. Sites on Netlify are left as they are.
- A project is taken off the list on the front page with the × on its
  card, in that browser only. It is still a project, and is back on the list
  the next time it is opened.
- An administrator can say, on the administration page, that new projects
  can only be started from templates made for Sprintless. For this the app needs the repository
  permission Administration, read and write; without it the server says so
  when it starts and runs all the same.
- A project whose Makefile lacks one of the commands in
  [the project contract](#the-project-contract) is listed, but no change can
  be started in it until they are there.
- On such a project, a developer or DevOps can let Claude add what is
  missing. Claude reads the files it needs from the repository and suggests
  a Makefile, and what else it takes, that wraps what the project already
  has. The suggestion is shown as a diff with what Claude assumed and could
  not verify, and can be asked for again with a note on what to do
  differently. Nothing is changed until someone approves it: that makes one
  commit on the main branch, and the project opens. This takes the
  Anthropic key from the administration page. A main branch that only takes
  pull requests refuses the commit, and the page says so.
- A project is only shown to people with access to its repository.
- On the administration page, an administrator hands out the roles
  (developer, DevOps, product owner, administrator) and sets the Anthropic API
  key. Someone with no role can look but not act.
- The pipeline, the changes, their results, the roles, the key and the tokens
  for Netlify are kept in `sprintless-<org>.json`, which only the user running
  the server can read.
- Without an app the server takes a personal token in `GITHUB_TOKEN`, as in
  `GITHUB_TOKEN=$(gh auth token)`. Then nobody signs in, so keep it on your
  own machine.

Use a test organization for now. Sprintless opens and merges real pull requests.

### Backing up the server's setup

The code is on GitHub, but the server holds things that are nowhere else: the
pipelines, the changes and release logs, the roles, the tokens an
administrator added, the vault with the secrets of the environments and its
key, the settings and the private key of the GitHub App. The server keeps a
copy of all of that in a bucket of an object store that speaks S3, once an
administrator has said which on the administration page, under Backups: the
address of the store, the bucket, the access key and the secret key.

- A backup is one file, `sprintless-<org>/<time>.sprintless-backup`, locked
  with a passphrase: it holds every token and key of the server, so it is
  never kept as it is. Sprintless makes the passphrase and shows it once,
  when the settings are first saved. **Keep it somewhere else than the
  server**, such as a password manager, with the address, the bucket and the
  two keys. Without the passphrase no backup can be opened. A new one can be
  made on the same page; the backups that are there stay locked with the one
  they were made with.
- Saving the settings makes a backup right away, so what is wrong with them
  shows then and not the day the backup is needed. After that a new one is
  made when the server starts and whenever something has changed since the
  last, looked at every hour. They are kept for 30 days, or as many as the
  page says; the ten newest are kept however old.
- More files of the server can be named to be taken along: the unit the
  service is started by, the settings of the proxy in front of it.
- The page shows when the last one was made and why one failed, and has a
  button that makes one now. So does `sprintless backup -org <name>`, run
  where the server is started.
- The secret key and the passphrase are never shown again once they are set.

To set the server up again on a new machine: install `sprintless`, and in the
folder the server is to be started in run

```
sprintless restore -org <name>
```

It asks for the address of the store, the bucket, the two keys and the
passphrase, and puts every file back where it was: the ones beside the server
in this folder (or the one named with `-to`), the others at their own place.
`-list` shows the backups there are and `-from` takes another than the newest.
Then start the server as before; where it is backed up to comes back with the
rest. What a new machine needs besides is Docker for the previews, the proxy
in front of the server and the DNS that points at it. The daily backups of the
repositories are not part of this: they are copies of what GitHub has, and
start anew.

## Sprintless Coder

Every project has a **Coder** tab, set apart from the others: a code editor
in the browser, on the project's folder on your dev environment and on the
branch of the change you are working on there. It is the same dev environment
the pipeline shows, and you choose it in either place.

- **The files are the ones on the machine.** What you type is written to the
  folder as you type it, and what changes there, through another editor, git
  or Claude, shows in the Coder as it happens. The `sprintless` tool on the
  machine does the reading and writing over a line it keeps open to the
  server, so nothing on the machine listens for connections.
- **Changes** lists what differs from the last commit, shows a file beside
  what it was, puts a file back, and commits. The tool pushes the commit and
  runs the local checks, as it does for a commit made in a terminal.
- **Preview** shows the project's local server, the one `make up` starts,
  beside the code. The same address opens in any browser, on a phone or for
  a colleague: the request goes to the Sprintless server, through the tool
  on your machine, to the local server. Whoever has the address sees the
  local server while it runs, so pass it on as you would a link to a draft.
- **Claude** changes the project when you ask. You pick how it is asked:
  *Claude Code on your machine*, which the tool starts there when it is
  installed, signed in as you are; or *Claude through Sprintless*, which the
  server asks with the Anthropic key from the administration page, reading
  and writing the files on your machine through the tool.

Each local server is shown on a name of its own, so that a website under
development is never on the same address as Sprintless, where it could act
as whoever is signed in. The names are under the server's own address, as
`SPRINTLESS_URL` gives it: with Sprintless on `sprintless.example.com`, a
local server is on a name such as `p1f0c9a2e4b6d8a0c2e4.sprintless.example.com`.
To have them under another domain, set it:

```bash
SPRINTLESS_PREVIEW_DOMAIN=preview.example.com
```

Point `*.sprintless.example.com` at the server in DNS and have the proxy in
front of it answer for those names with a wildcard certificate. A
proxy that makes certificates as names are asked for, as Caddy does with
`on_demand_tls`, can ask `GET /-/preview/known?domain=<name>` whether a name
is one of ours. On your own machine nothing needs setting: the names under
`localhost` are used.

### Developing on the Sprintless server

When the server has Docker, the list of dev environments also offers
**Sprintless server**: a container on the server, kept for you, where the
`sprintless` tool fetches the projects, runs `make setup`, `make up` and the
checks, and answers the Coder, as it would on your own machine. Your work
there is kept in a volume when the environment is stopped. There is no Claude
Code in it, so Claude is asked through Sprintless there.

The image comes with Sprintless and is built the first time an environment is
asked for: Debian with git, make and [mise](https://mise.jdx.dev), which
installs the tools each project pins. The container fetches and pushes with a
token the server hands it for one repository at a time, through the server's
GitHub App.

| Setting | What it does |
| --- | --- |
| `SPRINTLESS_DEV_MEMORY`, `SPRINTLESS_DEV_CPUS` | What one environment may use, as Docker writes them: `4g`, `2` |
| `SPRINTLESS_DEV_IMAGE` | An image of your own to make environments from, in place of the built-in one |
| `SPRINTLESS_DEV_NETWORK` | A Docker network to put the environments on |

The user the server runs as must be allowed to use Docker.

## Expansion machines

The Sprintless server is made for websites and smaller apps. A project that
is too much for it, or needs what its containers do not have, such as
Docker, is developed and tested on a machine of its own: an expansion
machine, which Sprintless makes at [Hetzner](https://www.hetzner.com/cloud).

- An administrator adds a token for Hetzner on the administration page,
  under Expansion machines. It is made in the Hetzner Cloud Console, in the
  project the machines are to be in, under Security, API tokens, with read
  and write. The token is tried before it is kept, and never shown again.
- A machine is made there for **one developer and one project**: pick the
  two, a place and a size, which is listed with what a month of it costs.
  Only a developer with access to the project's repository can be picked.
- It is a machine like the developer's own. The `sprintless` tool on it
  keeps the project's folder, runs `make setup`, `make seed` and the checks
  on every commit, starts `make up` when asked, and answers the Coder. The
  developer finds it among their machines, as `vm-<project>-<developer>`,
  once it has connected. That takes a few minutes: the machine installs git,
  make, mise and Docker when it first starts.
- It works on that one project and leaves the developer's other projects to
  their other machines.
- **Nothing on it listens for connections.** It dials the server, like any
  machine with the tool, and is put behind a firewall at Hetzner that lets
  nothing in, `sprintless-<org>`. So there is no way in over SSH either;
  what the machine did when it set itself up is in
  `/var/log/sprintless-setup.log`, read through Hetzner's console.
- It fetches and pushes with a token the server hands it for the one
  repository at a time, through the server's GitHub App, as a development
  environment on the server does.
- **Remove** deletes the machine at Hetzner, with everything on it: what has
  not been pushed from it is lost. When Hetzner refuses, the machine stays
  listed, so none is left there with nobody knowing of it. A project with
  machines cannot be taken out of Sprintless, and the token cannot be taken
  away, until they are removed.
- A machine costs money at Hetzner from the moment it is made until it is
  removed, whether or not anyone works on it. Sprintless does not stop or
  remove one by itself.

The server has to know the address people reach it at, over HTTPS, in
`SPRINTLESS_URL`: a machine is told to dial that. The machine acts as the
developer it was made for, with a token of theirs that lasts a year; the
token is in the script the machine is made with, which Hetzner keeps for the
machine alone to read.

One machine holds one copy of the project. A project whose containers have
fixed names or ports, which the [stack template](templates/stack) avoids,
cannot have its from-zero check and its `make up` running there at once.

This has been tried against a stand-in for Hetzner, not against Hetzner
itself, and no machine has set itself up with the script yet.

## Netlify subsites

A subsite is a project with a site of its own on Netlify that is served under
a path of another site there: the repository `podcast` at
`example.com/podcast`, while `example.com` is built from another repository
and is not deployed again when a subsite comes or goes.

- An administrator adds the account on Netlify on the administration page,
  with a personal access token made there.
- The site that hosts subsites is made ready once: run
  `npm install @netlify/blobs` in its repository, add
  [sprintless-subsites.js](internal/netlify/sprintless-subsites.js) as
  `netlify/edge-functions/sprintless-subsites.js`, and deploy it. The server
  hands the file out at `/netlify/sprintless-subsites.js`. The site must be
  built from GitHub through Netlify's app there.
- In the project's pipeline, someone with the DevOps role adds an environment
  of the kind Netlify subsite: the site to be served under, the path and the
  branch to deploy from. Sprintless makes the branch and the subsite's own
  site on Netlify, built from that branch, and has the other site hand the
  path over within a minute. A path the site has a page at is refused.
- The subsite's build is told its path in `BASE_PATH`, and has to put its
  pages and files under it; in Next.js that is `basePath`. The template that
  comes with Sprintless does.
- A change is released to it like to any environment deployed from a branch,
  and Netlify shows each pull request on an address of its own.
- Taking the environment out of the pipeline gives the path back. The
  subsite's site on Netlify is left as it is.
- An environment of the kind Netlify site can also be a site that is on
  Netlify already, when it is built from the project's repository on GitHub.
  It is taken as it is, except for the branch: releasing to an environment
  is moving its branch, so a site that is deployed from the main branch is
  set to be deployed from the branch that is picked. Netlify's answer is
  read, and the environment is not added when the branch was not set.
- Who can see a site or a subsite on Netlify is set on the environment, and
  can be changed at any time: public, private or offline. Private is what
  Netlify calls a private project: a visitor logs in on Netlify, and has to
  be in the account or invited to the site. It is asked for with a setting
  Netlify's API does not document, so the answer is read, and nothing is
  called private that Netlify did not make so. Someone who logs in to a
  private subsite sees it at its own address on Netlify, not under the path.
  Offline disables the site on Netlify, which keeps what it is set up with,
  and a subsite's path goes back to its host until the subsite is public or
  private again.

This has been tried against a stand-in for Netlify, not against Netlify itself.

## The project contract

Every Sprintless project has a Makefile with these targets. The
[Next.js template](templates/nextjs) and the
[static website template](templates/static) are working examples, and so is
the [stack template](templates/stack) for a project of several programs.
They are the ones the server brings to an organization.

| Command | What it does |
| --- | --- |
| `make setup` | Installs the pinned tools and the dependencies |
| `make up` | Runs the project locally |
| `make seed` | Fills the environment with test data. A project can do without it |
| `make test-<name>` | Runs one test suite; there can be any number of them |
| `make package` | Builds what gets deployed |

Tools are pinned per project with [mise](https://mise.jdx.dev), so every
machine runs the same versions. Docker is not required.

A project can be more than one website: an API, a worker, an app and an
admin, with a database beside them. The contract is the same, and the
[stack template](templates/stack) shows how it is met:

- `make up` starts everything, containers included, and stops everything
  when it is stopped.
- Everything is behind `PORT`: one program there passes each request on to
  the others, which listen on ports picked when they start. No other port
  is fixed.
- Each folder the project is in has containers and data of its own, so the
  fresh copy a commit is tested in never meets the one being worked in.

Such a project needs Docker where it runs. The development environments and
previews on the Sprintless server have none, so there it runs only when it
can be given what its containers hold another way; the template takes a
database's address in `DATABASE_URL`, from the secrets of the environment.
A developer works on it on a machine of their own, or on an
[expansion machine](#expansion-machines), which has Docker.

The sprintless tool installs what the contract needs on a developer's machine
when it is not there: mise with mise's own installer, and git, make and curl
the way the machine has of it. Where that takes a password, or a yes to macOS
installing its command line developer tools, it says what to do.

It also runs `make setup` for you: when a project is first fetched, when it
has not gone well yet, and again when the change you start working on asks
for other tools or packages than the folder has, which it tells by the
Makefile, `mise.toml` and the lock files of the usual package managers. So
`make setup` is where a project installs everything it needs.

A project with a `seed` target gets its test data whenever it is set up:
`make seed` is run right after `make setup`, on a developer's machine, in a
development environment and in a preview, so whoever opens a change has
something to look at. It has to work by itself there, with nothing started
by hand first, and be safe to run again: it adds what is missing and leaves
the rest. The tests do not lean on it; each makes what it needs.

That this holds is checked. Every project has the test **from-zero** among
its checks while developing: what is committed is put in an empty folder,
set up with `make setup`, packaged with `make package`, filled with
`make seed` when it has that, and started with `make up`, which has to
answer on `PORT`. A change that only works on the
machine it was written on does not leave it. Run it by hand in a project's
folder with `sprintless from-zero`. The Sprintless server installs its own
tools the same way, for the tests that are run there; what takes root, such
as `make` or the libraries a browser needs, is installed by whoever runs
the server, and the log says what is missing.

### Previews

A change that is submitted, as a draft or ready, is shown running on the
Sprintless server until it is merged: wherever its approval is asked for,
**Preview** opens it, beside the button that approves. While the change is
being spun up the page says so, and gives way to the website the moment it
answers. The server needs Docker for it, and the same domain local servers
are shown under (see Sprintless Coder below).

An approval can instead name an address of its own for **Preview** to open,
such as a staging website: click the approval in the pipeline and pick it.
`{branch}` and `{number}` in the address become the change's branch and its
pull request's number, as in `https://{branch}--shop.netlify.app`.

Each change gets a container of its own, made from the image development
environments are made from. The `sprintless` tool in it fetches the
change's branch, runs `make setup` and `make up` from zero, and passes on
what is asked to the website on `PORT`. So what is shown is the website as
it runs while it is developed, not what `make package` builds.

- A new commit on the change starts its preview again on that commit.
- When a preview answers, the server takes a picture of its front page, and
  that picture is the project's on the front page of Sprintless from then
  on, in place of the start of its README. Each preview that starts takes a
  new one, so it shows the project's latest change that is submitted. The
  browser that takes it runs in a container of its own, from an image the
  server builds the first time. A front page that answers with an error is
  not pictured.
- The secrets of the environment **Pull request preview** are its `.env`.
- The previews of a project share a volume, so the tools and packages one
  installed are there for the next.
- A preview is put to sleep when every approval its change waits for has
  been given, and when nobody has opened it for three hours. The next who
  opens it wakes it. Four run at a time; the ones looked at longest ago
  sleep. An administrator says how many run at a time on the
  administration page, under **Previews**; `SPRINTLESS_PREVIEW_MAX` is what
  holds until then. `SPRINTLESS_PREVIEW_IDLE` (such as `1h`) says how long
  one runs with nobody looking, and `SPRINTLESS_PREVIEW_MEMORY` and
  `SPRINTLESS_PREVIEW_CPUS` say what one may use, as Docker writes them.
- Whoever has a preview's address sees it, signed in or not. The address
  cannot be guessed; pass it on as you would a link to a draft.

### Releases

Every environment a change is released to has a **Release log**: what went
out when, whose change it was, who approved it at which gate, and which
other merged changes went out with it. When a later change takes an earlier
one along, the earlier one is in the log as having been out already when it
is let through itself.

While a release to a site on Netlify is on its way, the environment says
so, with what Netlify is doing, and then that it is out or why it failed;
the page tells you when it happens. For an environment that something else
deploys from a branch, Sprintless only knows that the branch was moved.

## Working on Sprintless

Sprintless follows its own contract:

```bash
make setup      # install the pinned Go version and the dependencies
make up         # run the website on http://127.0.0.1:7700
make test-unit  # run the tests
make package    # build a single binary into dist/
```

`make up` needs Docker. It never touches GitHub: it starts a
[Gitea](https://about.gitea.com) in a container on http://127.0.0.1:7790 that
stands in for it, and fills it the first time with what
[dev/seed.sh](dev/seed.sh) says:

- the organization `acme` with the people `ada`, `grace` and `linus`. Sign in
  to Sprintless as any of them with the password `sprintless`; the first one
  becomes the administrator. `ada` owns the organization.
- the repositories `webshop` and `customer-portal`, which follow the project
  contract and have issues to start changes from, and `legacy-api`, which has
  no Makefile. Not everyone has access to every one of them. The server adds
  `sprintless-nextjs-template`, `sprintless-static-template` and
  `sprintless-stack-template` when it starts, as it does on GitHub.
- the user `sprintless`, also with the password `sprintless`, which the server
  acts as and which sees everything in the Gitea.

Pull requests are opened and merged there, and a developer's machine connected
to this server fetches from and pushes to it. The server reads its settings
from `dev/.env`, which the script writes, and not from the `.env` a real
installation uses. `make down` stops the server and the Gitea, and
`make down WIPE=1` also empties the Gitea, so the next `make up` starts from
the beginning. `make demo` runs the made-up projects, with no Gitea and nobody
signing in.

Gitea has no sub-issues, so there are no epics to see there. It has no issue
types and no issue fields either, so a requirement written there gets
assignees and labels but no type and no priority; `make demo` shows those.

Where things are:

- `cmd/sprintless` is the single binary: the server, and the tool on a developer's machine.
- `internal/model` holds the pipeline and the rule for passing a gate.
- `internal/server` serves the API, the website and the install script.
- `internal/github` reads an organization and opens and merges pull requests.
- `internal/agent` keeps a developer's machine and the server in step.
- `internal/link` is the line between the two that Sprintless Coder works over.
- `internal/coder` is the chat with Claude in the Coder.
- `internal/devbox` keeps the development environments on the server.
- `internal/tui` is what `sprintless` shows in the terminal.
- `web` is the website in plain HTML, CSS and JavaScript, built into the binary.
  The Coder's editor is [Monaco](https://github.com/microsoft/monaco-editor),
  kept in `web/monaco.zip`; `dev/monaco.sh` fetches another version of it.
- `templates/nextjs` is a starting point for a project: a Next.js website with a
  backend. `templates/static` is another: a static website with no backend.
  Both are built into the binary; a file added to one is named in `templates/embed.go`.

## License

[MIT](LICENSE). Made by [OCM.digital](https://github.com/OCM-digital).
