# Working in this project

This is a Sprintless project. People and AI agents work in it the same way.

## The commands

Use the Makefile, not the tools behind it. A developer's machine, the
Sprintless server and GitHub all run the same targets.

- `make setup` installs the pinned tools and the packages.
- `make up` serves the website on http://localhost:3000.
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
