# Working in this project

This is a Sprintless project. People and AI agents work in it the same way.

## The commands

Use the Makefile, not the tools behind it. A developer's machine, the
Sprintless server and GitHub all run the same targets.

- `make setup` installs the pinned tools and the packages.
- `make up` serves the website on http://localhost:4780.
- `make test-html`, `make test-e2e` and `make test-links` run the tests.
- `make package` builds what gets deployed.

## The website

- It is plain HTML, CSS and pictures in `site/`, with no backend, no
  framework and no build step. Do not add any of those unless asked to: a
  page is a `.html` file, written by hand.
- JavaScript in a page is fine where the page needs it. Keep it in files in
  `site/`, with no packages to install and nothing to bundle.
- Pages point at each other and at their files with relative addresses
  (`about.html`, `style.css`), so the website also works under a path of
  another one. `404.html` is the exception.
- Every page has a language, a title and a viewport, and every picture an
  `alt`; `make test-html` fails otherwise.

## Changes

- Work happens on the branch of a change, never on `main`. A change is
  started in Sprintless (the website, or `sprintless` in a terminal), which
  creates the branch and checks it out.
- Commit often. Every commit is pushed to the change's branch and the checks
  for local development run on it.
- Do not open, merge or close pull requests by hand. The developer opens one
  from Sprintless when the checks have passed, and it is merged when its gate
  is met.

## Tests

- A test suite is a Makefile target called `test-<name>`. To add one, add the
  target; Sprintless finds it once the change is merged.
- `make test-html` reads the pages as files. What a visitor sees is tested in
  `e2e/`. `make test-links` follows every link from the front page, so a new
  page is covered once something links to it.
- Which tests a gate requires is decided in Sprintless, not in this
  repository. Do not skip or delete a test to get a change through.

## Keeping this a Sprintless project

Sprintless works with a project through a few things in this repository.
Whatever else changes, make sure these still hold when you are done:

- **The Makefile answers to the same commands.** `setup`, `up`, `package`
  and every `test-<name>` keep their names. Change what a target does, not
  what it is called. A renamed or removed test target is a check that every
  open change fails.
- **Tools come from `mise.toml`.** Every command in the Makefile runs through
  `mise exec --`, and `make setup` installs everything a fresh copy needs. A
  new tool is pinned in `mise.toml` and a new package in `package.json`,
  never installed on the machine by hand: the Sprintless server and GitHub
  start from a fresh copy and run `make setup` only.
- **Tests run on a fresh copy.** After `make setup`, every `make test-<name>`
  passes or fails by itself, with no server started by hand, no login and no
  file that is not in the repository. A test that needs the website starts
  it itself.
- **`make up` listens on `PORT`, and on no other port.** It is 4780 when it
  is not set, never 3000, and when the port is taken `make up` stops instead
  of moving to another one. Sprintless
  shows the running website to the developer through that port.
- **`make package` leaves `dist/website.tar.gz`**, which is what gets deployed.
- **The website works under a path.** `BASE_PATH` is set where the website is
  served under a path of another one, such as `/podcast`. Pages keep pointing at each other with relative addresses, not a hard-coded `/`.
- **`.env` belongs to Sprintless.** It is written from the secrets of an
  environment and replaced whenever they change. Do not edit or commit it,
  and never put a secret in a file that is committed. Code reads a new
  setting from the environment, and the developer adds its value in
  Sprintless.
- **Leave what Sprintless put here as it is:**
  `.github/workflows/sprintless.yml` (how a test is run on GitHub; its
  inputs and run-name are how Sprintless finds the run) and
  `netlify/edge-functions/sprintless-subsites.js`. `netlify.toml`
  is how Netlify builds the website; keep its command and publish folder in
  step with `build.js`.
- **Keep this file and `CLAUDE.md`**, and add to them when the project gets
  rules of its own.

When a request cannot be met without breaking one of these, say so and ask
before going on.
